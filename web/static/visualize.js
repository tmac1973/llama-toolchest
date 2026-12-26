// Visualize page (visualize.html): draws the selected benchmark runs with
// Plotly, which the page loads before this script. The pickers and the
// chart kinds are described in the page; DATA comes from the page's
// viz-data JSON tag.
(function () {
    // The options of every chart. showSendToCloud is on by default since
    // Plotly 4: it puts a "Share chart" button in the toolbar that uploads
    // the chart's data to Plotly's own server. The runs stay on this
    // machine, so the button is off, and there is no server to send to.
    //
    // "Reset camera to default" is removed: it goes to Plotly's camera,
    // not to the one scene3d sets, and from there a surface can be
    // invisible. "Reset camera to last save" stays and does what the
    // reader expects.
    var CONFIG = { displaylogo: false, responsive: true,
                   showSendToCloud: false, plotlyServerURL: '',
                   modeBarButtonsToRemove: ['resetCameraDefault3d'],
                   toImageButtonOptions: { filename: 'llama-toolchest-benchmark' } };

    // Under node (web/jstest) the module exports its pure helpers and
    // touches no page. The function declarations below are hoisted, so
    // they exist here already.
    var api = { pointsWith: pointsWith, buildGrid: buildGrid, paretoFront: paretoFront,
                surfaceChart: surfaceChart, scene3d: scene3d, CONFIG: CONFIG };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
        return;
    }

    // The runs, their dimensions and metrics, put in the page by
    // visualize.html as a JSON script tag.
    var DATA = JSON.parse(document.getElementById('viz-data').textContent);

    // Populate the pickers from what the runs actually vary on, so the
    // page can only offer an axis that has more than one value on it.
    var metricSel = document.getElementById('viz-metric');
    DATA.metrics.forEach(function (m) {
        metricSel.add(new Option(m.label + ' (' + m.unit + ')', m.key));
    });
    ['viz-x', 'viz-y', 'viz-panel'].forEach(function (id, i) {
        var sel = document.getElementById(id);
        DATA.dimensions.forEach(function (d) {
            sel.add(new Option(d.name, d.name));
        });
        // Default each picker to a different dimension when there are
        // enough to go around.
        if (DATA.dimensions.length > i) sel.selectedIndex = i;
    });
    var colorSel = document.getElementById('viz-color');
    colorSel.add(new Option('— none —', ''));
    DATA.dimensions.forEach(function (d) { colorSel.add(new Option(d.name, d.name)); });
    if (DATA.dimensions.length) colorSel.selectedIndex = 1;

    // Some charts need more vertical room than the CSS default gives the
    // plot div (a long leaderboard, several facet rows). They ask for a
    // minimum; the viewport-based default still wins when it is larger.
    var plotEl = document.getElementById('viz-plot');
    var defaultPlotHeight = plotEl.style.height;
    function setPlotHeight(px) {
        plotEl.style.height = px ? 'max(' + px + 'px, ' + defaultPlotHeight + ')'
                                 : defaultPlotHeight;
    }

    // POINTS is DATA.points restricted to the runs that have a value for
    // the metric being plotted (see pointsWith).
    var POINTS = DATA.points;

    // pointsWith returns the points that have a value for metric m, or
    // all of them when m is null. Not every run carries every metric: a
    // run measured before memory was recorded, or under a router below
    // log verbosity 4, has timings and no footprint. Such a run has to be
    // left out of a memory chart rather than drawn at zero, which would
    // claim it used none.
    function pointsWith(points, m) {
        if (!m) return points;
        return points.filter(function (p) { return p.metrics[m.key] !== undefined; });
    }

    function dim(name) {
        return DATA.dimensions.filter(function (d) { return d.name === name; })[0];
    }
    function metric(key) {
        return DATA.metrics.filter(function (m) { return m.key === key; })[0];
    }
    // Numeric axes are plotted as numbers so the spacing between values
    // is real; categorical ones keep their text.
    function coord(d, value) {
        if (value === undefined) return null;
        return d && d.numeric ? parseFloat(value) : value;
    }

    // The detail text arrives with real newlines (the compare view puts
    // it in a title attribute, where those work). Plotly hover labels
    // only break lines on <br>, so without this the whole configuration
    // renders as one line running off both edges of the chart.
    function hoverDetail(p) {
        return p.detail.replace(/\n/g, '<br>');
    }

    function note(text) {
        var el = document.getElementById('viz-note');
        el.textContent = text || '';
        // 'block', not '': an empty inline display falls back to the
        // stylesheet's display:none, which kept every note invisible.
        el.style.display = text ? 'block' : 'none';
    }

    // Which pickers each chart uses. A picker a chart ignores is hidden
    // rather than greyed out — a disabled control begs the question of
    // what would enable it.
    var CONTROLS = {
        scatter:     { metric: true, x: true },
        leaderboard: { metric: true },
        heatmap:     { metric: true, x: true, y: true },
        facets:      { metric: true, x: true, y: true, panel: true },
        pareto:      { color: true },
        parcoords:   { metric: true },
        surface3d:   { metric: true, x: true, y: true },
        scatter3d:   { metric: true, x: true, y: true }
    };

    function vizRender() {
        var chart = document.getElementById('viz-chart').value;
        var spec = CONTROLS[chart] || {};
        [['metric', 'viz-metric-wrap'], ['x', 'viz-x-wrap'], ['y', 'viz-y-wrap'],
         ['panel', 'viz-panel-wrap'], ['color', 'viz-color-wrap']].forEach(function (c) {
            document.getElementById(c[1]).style.display = spec[c[0]] ? '' : 'none';
        });

        var m = metric(document.getElementById('viz-metric').value);
        var x = dim(document.getElementById('viz-x').value);
        var y = dim(document.getElementById('viz-y').value);
        var pnl = dim(document.getElementById('viz-panel').value);

        if ((spec.x && !x) || (spec.metric && !m)) {
            note('These runs do not vary on anything that can be put on an axis.');
            Plotly.purge('viz-plot');
            return;
        }
        if (spec.y && (!y || y.name === x.name)) {
            note('This chart needs two different parameters. Pick a different Y axis, or switch to the scatter chart.');
            Plotly.purge('viz-plot');
            return;
        }
        if (spec.panel && (!pnl || pnl.name === x.name || pnl.name === y.name)) {
            note('Faceted heatmaps need a third parameter for the panels, different from both axes. Pick another under Panels, or switch to the plain heatmap.');
            Plotly.purge('viz-plot');
            return;
        }
        POINTS = pointsWith(DATA.points, spec.metric ? m : null);
        if (spec.metric && !POINTS.length) {
            note('None of these runs recorded ' + m.label.toLowerCase() + '. Memory is measured only when llama.cpp is set to Model loading detail 4, on the Settings page.');
            Plotly.purge('viz-plot');
            return;
        }
        var dropped = DATA.points.length - POINTS.length;
        note(dropped ? dropped + (dropped === 1 ? ' run is' : ' runs are') +
                       ' not shown: no ' + m.label.toLowerCase() + ' was recorded for ' +
                       (dropped === 1 ? 'it.' : 'them.') : '');
        setPlotHeight(0);

        if (chart === 'scatter') return renderScatter(m, x, m.label + ' by ' + x.name);
        if (chart === 'leaderboard') return renderLeaderboard(m);
        if (chart === 'facets') return renderFacets(m, x, y, pnl);
        if (chart === 'pareto') return renderPareto(dim(document.getElementById('viz-color').value));
        if (chart === 'parcoords') return renderParcoords(m);
        return renderTwoAxis(chart, m, x, y, m.label + ' by ' + x.name + ' and ' + y.name);
    }

    function renderScatter(m, x, title) {
        var pts = POINTS.filter(function (p) { return p.dims[x.name] !== undefined; });
        var trace = {
            type: 'scatter', mode: 'markers',
            x: pts.map(function (p) { return coord(x, p.dims[x.name]); }),
            y: pts.map(function (p) { return p.metrics[m.key]; }),
            text: pts.map(hoverDetail),
            hovertemplate: '%{text}<extra></extra>',
            marker: { size: 11, color: pts.map(function (p) { return p.metrics[m.key]; }),
                      colorscale: 'Viridis', reversescale: !m.higher_is_better,
                      showscale: false, line: { width: 1, color: 'rgba(0,0,0,0.35)' } }
        };
        Plotly.newPlot('viz-plot', [trace], layout(title, x.name, m.label + ' (' + m.unit + ')'), CONFIG);
    }

    // fmt renders a metric value the way the charts print it: whole
    // milliseconds for time to first token, one decimal for the speeds.
    function fmt(m, v) { return v.toFixed(m.key === 'ttft' ? 0 : 1); }

    // buildGrid places each run's metric on the (x, y) index grid the
    // heatmap family reads. Missing combinations stay null, which Plotly
    // draws as a gap rather than a zero — a sweep with holes in it
    // should look like it has holes.
    //
    // When several runs land on the same cell — a third parameter varies
    // that the two axes cannot show — the cell keeps the BEST value and
    // the collision is counted so the caller can say so. It used to keep
    // whichever run happened to come last, which silently showed an
    // arbitrary configuration's numbers.
    function buildGrid(pts, m, x, y) {
        var z = y.values.map(function () { return x.values.map(function () { return null; }); });
        var collisions = 0;
        pts.forEach(function (p) {
            var xi = x.values.indexOf(p.dims[x.name]);
            var yi = y.values.indexOf(p.dims[y.name]);
            if (xi < 0 || yi < 0) return;
            var v = p.metrics[m.key], cur = z[yi][xi];
            if (cur === null) { z[yi][xi] = v; return; }
            collisions++;
            z[yi][xi] = m.higher_is_better ? Math.max(cur, v) : Math.min(cur, v);
        });
        return { z: z, collisions: collisions };
    }

    function collisionNote(collisions) {
        if (!collisions) return;
        note(collisions + ' cell' + (collisions === 1 ? ' has' : 's have') +
             ' runs from more than one configuration (a parameter not on the axes varies) — each cell shows its best value. The faceted heatmaps chart can split that parameter out.');
    }

    // Heatmap, 3D surface and 3D scatter all read the same grid: the
    // metric at each (x, y) pair.
    function renderTwoAxis(chart, m, x, y, title) {
        var grid = buildGrid(POINTS, m, x, y);
        var z = grid.z;
        if (chart !== 'scatter3d') collisionNote(grid.collisions);

        if (chart === 'heatmap') {
            // Cells are placed at INDICES, not at the parameter's own
            // values, with the values supplied as tick labels.
            //
            // Two reasons. A sweep of 1024/2048/4096/8192 on a real
            // numeric axis draws cells of wildly different widths, and
            // area reads as importance; every point of a grid deserves
            // equal space. And Plotly's category axis cannot be relied
            // on for values that look like numbers — it registered the
            // categories but still auto-ranged the axis numerically,
            // which put every tile outside the visible area and left a
            // chart showing nothing but its labels. Indices are
            // unambiguous.
            var xi = indices(x), yi = indices(y);
            var trace = {
                type: 'heatmap', x: xi, y: yi, z: z, text: gridHover(z, m, x, y),
                colorscale: 'Viridis', reversescale: !m.higher_is_better,
                hoverongaps: false, hovertemplate: '%{text}<extra></extra>',
                xgap: 2, ygap: 2,
                colorbar: { title: { text: m.unit } }
            };
            // The number in every cell: a heatmap you have to read by
            // shade is a heatmap you cannot read.
            var ann = [];
            yi.forEach(function (yv, j) {
                xi.forEach(function (xv, i) {
                    if (z[j][i] === null) return;
                    ann.push({ x: xv, y: yv, text: fmt(m, z[j][i]),
                               showarrow: false, font: { size: 11, color: '#fff' } });
                });
            });
            var lay = layout(title, x.name, y.name);
            lay.annotations = ann;
            Object.assign(lay.xaxis, indexTicks(x));
            Object.assign(lay.yaxis, indexTicks(y));
            lay.xaxis.showgrid = false; lay.yaxis.showgrid = false;
            Plotly.newPlot('viz-plot', [trace], lay, CONFIG);
            return;
        }

        if (chart === 'surface3d') {
            var chart3 = surfaceChart(z, m, x, y, themed().grid);
            Plotly.newPlot('viz-plot', [chart3.trace], layout3d(title, chart3.scene), CONFIG);
            return;
        }

        var pts = POINTS.filter(function (p) {
            return p.dims[x.name] !== undefined && p.dims[y.name] !== undefined;
        });
        var t3 = {
            type: 'scatter3d', mode: 'markers',
            x: pts.map(function (p) { return coord(x, p.dims[x.name]); }),
            y: pts.map(function (p) { return coord(y, p.dims[y.name]); }),
            z: pts.map(function (p) { return p.metrics[m.key]; }),
            text: pts.map(hoverDetail),
            hovertemplate: '%{text}<extra></extra>',
            marker: { size: 6, color: pts.map(function (p) { return p.metrics[m.key]; }),
                      colorscale: 'Viridis', reversescale: !m.higher_is_better,
                      colorbar: { title: { text: m.unit } } }
        };
        Plotly.newPlot('viz-plot', [t3], layout3d(title, scene3d(x, y, m, themed().grid)), CONFIG);
    }

    // indices and indexTicks put a parameter on an axis by position: each
    // value sits at its index and is named by its tick label.
    function indices(d) { return d.values.map(function (_, i) { return i; }); }
    function indexTicks(d) {
        return { tickmode: 'array', tickvals: indices(d), ticktext: d.values };
    }

    // gridHover is the hover text of every cell of a grid. It names the
    // parameters' real values, because the axes only know the indices.
    function gridHover(z, m, x, y) {
        return y.values.map(function (yv, j) {
            return x.values.map(function (xv, i) {
                return x.name + ' ' + xv + '<br>' + y.name + ' ' + yv + '<br>' +
                    (z[j][i] === null ? 'no run at this combination'
                                      : m.label + ' ' + fmt(m, z[j][i]) + ' ' + m.unit);
            });
        });
    }

    // surfaceChart is the trace and the scene of the 3D surface. Like the
    // heatmap it is drawn on indices, so a sweep of 1024/2048/4096 gets
    // equal steps and its ticks are the values that were measured.
    function surfaceChart(z, m, x, y, gridcolor) {
        var scene = scene3d(x, y, m, gridcolor);
        Object.assign(scene.xaxis, indexTicks(x));
        Object.assign(scene.yaxis, indexTicks(y));
        return {
            trace: { type: 'surface', x: indices(x), y: indices(y), z: z,
                     text: gridHover(z, m, x, y),
                     colorscale: 'Viridis', reversescale: !m.higher_is_better,
                     colorbar: { title: { text: m.unit } },
                     hovertemplate: '%{text}<extra></extra>' },
            scene: scene
        };
    }

    // scene3d is the box that both 3D charts are drawn in.
    //
    // The camera is higher than Plotly's own, which is at 1.25 on all
    // three axes. A measurement that rises steadily along both parameters
    // is a flat plane that climbs towards the camera, and Plotly's camera
    // lies exactly in that plane: it saw the surface from its edge, which
    // has no thickness, and the chart came up empty. While the camera's
    // height (z) is more than its x and its y, no such plane can contain
    // it, however the rise is shared between the two parameters.
    //
    // That holds for a cube only. By default Plotly makes the box follow
    // the ranges of the data when they are of a similar size, which tilts
    // the plane, so the cube is asked for.
    //
    // The camera looks at a point a little below the middle of the box.
    // This leaves room for the tick labels at the near corner.
    function scene3d(x, y, m, gridcolor) {
        var ax = function (name) { return { title: { text: name }, gridcolor: gridcolor }; };
        return {
            xaxis: ax(x.name), yaxis: ax(y.name),
            zaxis: ax(m.label + ' (' + m.unit + ')'),
            aspectmode: 'cube',
            camera: { eye: { x: 1.1, y: 1.1, z: 1.85 }, center: { x: 0, y: 0, z: -0.15 } }
        };
    }

    // The categorical palette, in fixed assignment order. Validated for
    // colour-vision-deficiency separation, chroma, and contrast against
    // this page's dark surface (all its themes but Light are dark).
    // Identity is never colour alone: every coloured trace is also in
    // the legend and carries its full configuration on hover.
    var CAT = ['#3987e5', '#d95926', '#199e70', '#c98500', '#d55181',
               '#008300', '#9085e9', '#e66767'];
    // A ninth category cannot get a distinguishable hue, so it and
    // everything after fold to grey rather than cycling the palette.
    var CAT_OVERFLOW = '#6b7079';

    // The leaderboard answers the first question directly: which run
    // won. Best at the top, its value on the bar, config on hover.
    function renderLeaderboard(m) {
        // Ascending for higher-is-better: Plotly draws the first bar of
        // a category axis at the BOTTOM, so ascending puts the winner
        // on top.
        var pts = POINTS.slice().sort(function (a, b) {
            return m.higher_is_better
                ? a.metrics[m.key] - b.metrics[m.key]
                : b.metrics[m.key] - a.metrics[m.key];
        });
        // Short labels are almost always unique (BuildRunLabels widens
        // until they are), but true repeat runs can share one, and a
        // category axis would silently stack their bars — suffix dupes.
        var counts = {};
        var labels = pts.map(function (p) {
            counts[p.label] = (counts[p.label] || 0) + 1;
            return counts[p.label] > 1 ? p.label + ' (' + counts[p.label] + ')' : p.label;
        });
        var trace = {
            type: 'bar', orientation: 'h',
            x: pts.map(function (p) { return p.metrics[m.key]; }),
            y: labels,
            customdata: pts.map(hoverDetail),
            hovertemplate: '%{customdata}<extra></extra>',
            texttemplate: '%{x:.' + (m.key === 'ttft' ? 0 : 1) + 'f}',
            textposition: 'auto',
            marker: { color: pts.map(function (p) { return p.metrics[m.key]; }),
                      colorscale: 'Viridis', reversescale: !m.higher_is_better }
        };
        var lay = layout(m.label + ' — best on top', m.label + ' (' + m.unit + ')', '');
        lay.yaxis.type = 'category';
        lay.yaxis.automargin = true;
        setPlotHeight(34 * pts.length + 160);
        Plotly.newPlot('viz-plot', [trace], lay, CONFIG);
    }

    // The Pareto view is for when the two speeds pull in different
    // directions: it shows what each configuration trades away. The
    // frontier — runs no other run beats on BOTH speeds — is ringed.
    function renderPareto(colorDim) {
        var pts = DATA.points.filter(function (p) {
            return p.metrics.prompt > 0 && p.metrics.gen > 0;
        });
        if (pts.length < 2) {
            note('These runs did not record both prompt and generation speeds, so there is no trade-off to draw.');
            Plotly.purge('viz-plot');
            return;
        }
        var onFront = paretoFront(pts);

        var traces = [];
        if (colorDim) {
            // One trace per value: a legend entry each, colours assigned
            // in the dimension's sorted order so they never reshuffle.
            colorDim.values.forEach(function (v, i) {
                var group = pts.filter(function (p) { return p.dims[colorDim.name] === v; });
                if (group.length) traces.push(paretoTrace(group, colorDim.name + ' ' + v,
                                                          i < CAT.length ? CAT[i] : CAT_OVERFLOW));
            });
            var rest = pts.filter(function (p) { return p.dims[colorDim.name] === undefined; });
            if (rest.length) traces.push(paretoTrace(rest, 'no ' + colorDim.name, CAT_OVERFLOW));
        } else {
            traces.push(paretoTrace(pts, 'runs', CAT[0]));
        }
        var front = pts.filter(function (p) { return onFront[p.run_id]; })
            .sort(function (a, b) { return a.metrics.prompt - b.metrics.prompt; });
        traces.push({
            type: 'scatter', mode: 'lines+markers', name: 'Pareto frontier',
            x: front.map(function (p) { return p.metrics.prompt; }),
            y: front.map(function (p) { return p.metrics.gen; }),
            line: { dash: 'dot', width: 1.5, color: themed().font },
            marker: { symbol: 'circle-open', size: 17, line: { width: 1.5 } },
            hoverinfo: 'skip'
        });
        Plotly.newPlot('viz-plot', traces,
            layout('Prompt vs generation speed — up and right is better',
                   'Prompt speed (tok/s)', 'Generation speed (tok/s)'),
            CONFIG);
    }

    // paretoFront returns the run IDs (as keys set to true) of the runs
    // that no other run beats on both prompt and generation speed.
    // Frontier scan: walk in descending prompt order keeping the best
    // generation speed seen; a run not beating it is dominated. Of runs
    // with the same prompt speed, only the fastest generation can be on
    // the frontier.
    function paretoFront(pts) {
        var byPrompt = pts.slice().sort(function (a, b) {
            return b.metrics.prompt - a.metrics.prompt || b.metrics.gen - a.metrics.gen;
        });
        var bestGen = -Infinity, onFront = {};
        byPrompt.forEach(function (p) {
            if (p.metrics.gen > bestGen) { bestGen = p.metrics.gen; onFront[p.run_id] = true; }
        });
        return onFront;
    }
    function paretoTrace(group, name, color) {
        return {
            type: 'scatter', mode: 'markers', name: name,
            x: group.map(function (p) { return p.metrics.prompt; }),
            y: group.map(function (p) { return p.metrics.gen; }),
            text: group.map(hoverDetail),
            hovertemplate: '%{text}<extra></extra>',
            marker: { size: 11, color: color, line: { width: 1, color: 'rgba(0,0,0,0.35)' } }
        };
    }

    // Faceted heatmaps: the two-parameter grid, once per value of a
    // third parameter, every panel on ONE shared colour scale — that
    // shared scale is the point, it is what makes panels comparable.
    function renderFacets(m, x, y, pnl) {
        var n = pnl.values.length;
        var cols = Math.min(n, 3), rows = Math.ceil(n / cols);
        var t = themed();
        var lay = {
            title: { text: m.label + ' by ' + x.name + ' and ' + y.name + ' — one panel per ' + pnl.name },
            grid: { rows: rows, columns: cols, pattern: 'independent',
                    xgap: 0.16, ygap: rows > 1 ? 0.22 : 0 },
            margin: { l: 70, r: 30, t: 80, b: 60 },
            paper_bgcolor: t.paper, plot_bgcolor: t.plot, font: { color: t.font },
            coloraxis: { colorscale: 'Viridis', reversescale: !m.higher_is_better,
                         colorbar: { title: { text: m.unit } } },
            annotations: []
        };
        var xi = x.values.map(function (_, i) { return i; });
        var yi = y.values.map(function (_, i) { return i; });
        var traces = [], collisions = 0;
        pnl.values.forEach(function (pv, k) {
            var axn = k === 0 ? '' : String(k + 1);
            var inPanel = POINTS.filter(function (p) { return p.dims[pnl.name] === pv; });
            var grid = buildGrid(inPanel, m, x, y);
            collisions += grid.collisions;
            var hover = y.values.map(function (yv, j) {
                return x.values.map(function (xv, i) {
                    return pnl.name + ' ' + pv + '<br>' + x.name + ' ' + xv + '<br>' + y.name + ' ' + yv + '<br>' +
                        (grid.z[j][i] === null ? 'no run at this combination'
                                               : m.label + ' ' + fmt(m, grid.z[j][i]) + ' ' + m.unit);
                });
            });
            traces.push({
                type: 'heatmap', x: xi, y: yi, z: grid.z, text: hover,
                coloraxis: 'coloraxis', hoverongaps: false,
                hovertemplate: '%{text}<extra></extra>', xgap: 2, ygap: 2,
                xaxis: 'x' + axn, yaxis: 'y' + axn
            });
            // The panel's name, pinned above its own plot area.
            lay.annotations.push({
                xref: 'x' + axn + ' domain', yref: 'y' + axn + ' domain',
                x: 0.5, y: 1, yshift: 16, showarrow: false,
                text: pnl.name + ' ' + pv, font: { size: 12 }
            });
            // Cell values, same reasoning as the single heatmap.
            yi.forEach(function (yv, j) {
                xi.forEach(function (xv, i) {
                    if (grid.z[j][i] === null) return;
                    lay.annotations.push({
                        xref: 'x' + axn, yref: 'y' + axn, x: xv, y: yv,
                        text: fmt(m, grid.z[j][i]), showarrow: false,
                        font: { size: 10, color: '#fff' }
                    });
                });
            });
            // Axis titles only on the outer edge — repeating them in
            // every panel drowns the numbers.
            lay['xaxis' + axn] = { tickmode: 'array', tickvals: xi, ticktext: x.values,
                                   showgrid: false,
                                   title: Math.floor(k / cols) === rows - 1 ? { text: x.name } : undefined };
            lay['yaxis' + axn] = { tickmode: 'array', tickvals: yi, ticktext: y.values,
                                   showgrid: false,
                                   title: k % cols === 0 ? { text: y.name } : undefined };
        });
        collisionNote(collisions);
        if (rows > 1) setPlotHeight(rows * 300 + 160);
        Plotly.newPlot('viz-plot', traces, lay, CONFIG);
    }

    // Parallel coordinates: every run as a line crossing one axis per
    // parameter and measurement. Drag along an axis to keep only the
    // lines through that band — the tool for "what do my fastest runs
    // have in common". Plotly's parcoords has no hover; brushing is the
    // interaction.
    function renderParcoords(m) {
        if (!DATA.dimensions.length) {
            note('These runs do not vary on anything that can be put on an axis.');
            Plotly.purge('viz-plot');
            return;
        }
        var t = themed();
        // Parameter axes are index-coded with the values as tick labels
        // — the same equal-spacing decision as the heatmap — and a run
        // missing a parameter (outside that sweep) gets an explicit "—"
        // slot instead of a broken line.
        var axes = DATA.dimensions.map(function (d) {
            var missing = false;
            var vals = POINTS.map(function (p) {
                var i = d.values.indexOf(p.dims[d.name]);
                if (i < 0) { missing = true; return d.values.length; }
                return i;
            });
            var ticks = d.values.slice();
            if (missing) ticks.push('—');
            return { label: d.name, values: vals,
                     tickvals: ticks.map(function (_, i) { return i; }),
                     ticktext: ticks };
        });
        // A metric axis needs a value on every line it crosses; one that
        // some run lacks would break the line rather than gap it, so
        // such a metric is left off this chart entirely.
        DATA.metrics.forEach(function (mm) {
            var vals = POINTS.map(function (p) { return p.metrics[mm.key]; });
            if (vals.some(function (v) { return v === undefined; })) return;
            axes.push({ label: mm.label + ' (' + mm.unit + ')', values: vals });
        });
        var trace = {
            type: 'parcoords', dimensions: axes,
            line: { color: POINTS.map(function (p) { return p.metrics[m.key]; }),
                    colorscale: 'Viridis', reversescale: !m.higher_is_better,
                    showscale: true, colorbar: { title: { text: m.unit } } },
            labelfont: { color: t.font }, tickfont: { color: t.font },
            rangefont: { color: t.font }
        };
        Plotly.newPlot('viz-plot', [trace], {
            title: { text: 'Every run across all parameters — lines coloured by ' + m.label.toLowerCase() },
            margin: { l: 90, r: 60, t: 90, b: 30 },
            paper_bgcolor: t.paper, font: { color: t.font }
        }, CONFIG);
    }

    // Plotly paints its own background, so the charts are told the
    // page's colours rather than assuming a white page.
    //
    // The background is the RESOLVED card colour, not transparent. On
    // screen the two are indistinguishable — the plot sits on the card
    // either way — but the toolbar's PNG snapshot bakes in whatever
    // these are: a transparent export put this theme's pale labels on
    // nothing, which reads as a checkerboard with the axes missing in
    // any image viewer.
    function themed() {
        var css = getComputedStyle(document.body);
        var bg = (css.getPropertyValue('--pico-card-background-color') || '').trim()
                 || '#fff';
        return { paper: bg, plot: bg,
                 font: css.getPropertyValue('--pico-color') || '#333',
                 grid: css.getPropertyValue('--pico-muted-border-color') || '#ccc' };
    }
    function layout(title, xt, yt) {
        var t = themed();
        return {
            title: { text: title }, margin: { l: 70, r: 30, t: 50, b: 60 },
            hoverlabel: { align: 'left' },
            paper_bgcolor: t.paper, plot_bgcolor: t.plot, font: { color: t.font },
            xaxis: { title: { text: xt }, gridcolor: t.grid, zeroline: false },
            yaxis: { title: { text: yt }, gridcolor: t.grid, zeroline: false }
        };
    }
    function layout3d(title, scene) {
        var t = themed();
        return {
            title: { text: title }, margin: { l: 0, r: 0, t: 50, b: 0 },
            hoverlabel: { align: 'left' },
            paper_bgcolor: t.paper, font: { color: t.font },
            scene: scene
        };
    }

    // newPlot, not react. Plotly.react is for feeding new data to the
    // SAME chart; it keeps axis state across the call, and this page
    // switches between chart kinds whose axes are not comparable —
    // going from a numeric scatter to a category heatmap left the
    // heatmap with the scatter's numeric range, so every tile sat
    // outside the visible area and the chart came up empty with only
    // its labels showing. Rebuilding each time costs nothing at these
    // data sizes.
    //
    // The first render happens LAST: everything above it is function
    // declarations (hoisted) plus var-assigned tables like CONTROLS and
    // CAT, which hold their values only once execution passes them.
    window.vizRender = vizRender;
    vizRender();
})();
