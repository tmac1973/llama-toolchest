# Vendored files

These files are copies of published packages, kept here so the app works
without internet access. The minified files carry no version header, so
the version of each is recorded here. Change the line when you update a
file, and check it against the published package (unpkg or jsDelivr).

| File | Package | Version |
|------|---------|---------|
| `htmx.min.js` | [htmx.org](https://www.npmjs.com/package/htmx.org) `dist/htmx.min.js` | 2.0.11 |
| `htmx-sse.js` | [htmx-ext-sse](https://www.npmjs.com/package/htmx-ext-sse) `sse.js` | 2.2.4 |
| `pico.min.css` | [@picocss/pico](https://www.npmjs.com/package/@picocss/pico) `css/pico.min.css` | 2.1.1 |
| `plotly.min.js` | [plotly.js](https://github.com/plotly/plotly.js) `dist/plotly.min.js` | 4.4.0 |
| `model-viewer.min.js` | [@google/model-viewer](https://www.npmjs.com/package/@google/model-viewer) `dist/model-viewer.min.js` (Apache-2.0) | 4.4.0 |
| `scalar/standalone.js` | [@scalar/api-reference](https://www.npmjs.com/package/@scalar/api-reference) | see `scalar/README.md` |
| `fonts/ibm-plex-mono-<weight>.woff2` | [@fontsource/ibm-plex-mono](https://www.npmjs.com/package/@fontsource/ibm-plex-mono) `files/ibm-plex-mono-latin-<weight>-normal.woff2` | 5.2.7 (font 2.3, Google Fonts v20) |
| `fonts/ibm-plex-sans.woff2` | [@fontsource-variable/ibm-plex-sans](https://www.npmjs.com/package/@fontsource-variable/ibm-plex-sans) `files/ibm-plex-sans-latin-wght-normal.woff2` | 5.2.7 (font 3.201, Google Fonts v23) |

The fonts are the Latin subset of [IBM Plex](https://github.com/IBM/plex)
Sans and Mono. They were added without a note of their source. The packages
above hold the same files, byte for byte, and so do some of their other
versions. IBM's own releases hold different files, because they are not cut
down to Latin.
