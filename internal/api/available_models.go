package api

import (
	"context"
	"net/url"

	"github.com/tmac1973/llama-toolchest/internal/process"
)

// availableModelGroup is one engine's part of the Available Models card,
// after llama.cpp's own rows.
type availableModelGroup struct {
	// TabID is the engine's engineTab.ID.
	TabID string
	Label string
	Rows  []availableModelRow
}

// otherModelGroups are the Available Models groups of the engines past
// llama.cpp, in the engine tab order: Generation, Radiance, Basalt, Strata,
// each fork, Endpoints. Engines that serve nothing now are left out.
func (s *Server) otherModelGroups(ctx context.Context) []availableModelGroup {
	var groups []availableModelGroup
	add := func(g availableModelGroup) {
		if len(g.Rows) > 0 {
			groups = append(groups, g)
		}
	}
	add(s.genModelGroup())

	upstream := s.upstreamModels(ctx)
	rad := availableModelGroup{TabID: tabRadiance, Label: engineTabLabels[tabRadiance]}
	bas := availableModelGroup{TabID: tabBasalt, Label: engineTabLabels[tabBasalt]}
	str := availableModelGroup{TabID: tabStrata, Label: engineTabLabels[tabStrata]}
	ep := availableModelGroup{TabID: tabEndpoints, Label: engineTabLabels[tabEndpoints]}
	for _, m := range upstream {
		row := availableModelRow{ID: m.Name, PublicName: m.Name, Kind: upstreamRowKind(m), NoLoad: true, State: upstreamRowState(m)}
		switch m.Kind {
		case upstreamBasalt:
			row.Tooltip = "Basalt instance " + m.Managed.ID + ". It has one model loaded at a time, and loads the one a request names."
			// A model of a running instance can be loaded before its
			// first request.
			if row.State == "" && s.basaltStatus(m.Managed.ID).State == process.StateRunning {
				row.NoLoad = false
				row.LoadURL = "/api/basalt/instances/" + url.PathEscape(m.Managed.ID) + "/load?model=" + url.QueryEscape(m.Name)
				row.LoadTitle = "Load now. Basalt unloads the model this instance has loaded."
			}
			bas.Rows = append(bas.Rows, row)
		case upstreamStrata:
			row.Tooltip = "Strata instance " + m.Managed.ID + ". It has one model, which loads when the instance starts."
			// Idle stop stopped the instance, or it did not run yet.
			if row.State == "" && !s.strataEngine.active(m.Managed.ID) {
				row.NoLoad = false
				row.LoadURL = "/api/strata/instances/" + url.PathEscape(m.Managed.ID) + "/start"
				row.LoadTitle = "Start the instance now. It uses its whole GPU."
			}
			str.Rows = append(str.Rows, row)
		case upstreamRadiance:
			row.Tooltip = "Radiance instance " + m.Radiance.ID + ". Radiance loads and parks its models itself."
			// A parked or cold model of a running instance can be
			// loaded now, instead of on its first request.
			if row.State == "" && s.radianceStatus(m.Radiance.ID).State == process.StateRunning {
				row.NoLoad = false
				row.LoadURL = "/api/radiance/instances/" + url.PathEscape(m.Radiance.ID) + "/load?model=" + url.QueryEscape(m.Name)
				row.LoadTitle = "Load now. Radiance parks another model of this instance if it needs the room."
			}
			rad.Rows = append(rad.Rows, row)
		default:
			row.Tooltip = "External endpoint " + m.Endpoint.ID + "."
			ep.Rows = append(ep.Rows, row)
		}
	}
	add(rad)
	add(bas)
	add(str)
	for _, g := range s.forkModelGroups() {
		add(g)
	}
	add(ep)
	return groups
}

// upstreamRowState is an upstream model's state as the card shows it:
// "loaded", "loading" or "" (unloaded).
func upstreamRowState(m endpointModel) string {
	if st := endpointModelState(m.Remote.State); st != "unloaded" {
		return st
	}
	return ""
}

// upstreamRowKind names an upstream model that does not chat, as the card's
// llama.cpp sections do: "embedding", "reranking", or "" for the rest.
func upstreamRowKind(m endpointModel) string {
	c := m.Remote.Capabilities
	switch {
	case c.CanChat():
		return ""
	case c.Rerank:
		return "reranking"
	case c.Embedding:
		return "embedding"
	}
	return ""
}

// genModelGroup lists the generation instances clients can call: enabled
// and measured. One that is stopped starts on its first request. A rigging
// instance shows as loaded only during a job.
func (s *Server) genModelGroup() availableModelGroup {
	g := availableModelGroup{TabID: tabGeneration, Label: engineTabLabels[tabGeneration]}
	if !s.genEnabled() {
		return g
	}
	for _, inst := range s.gen.Instances() {
		if !genServed(inst) {
			continue
		}
		kind, when := "image", "A stopped instance starts on its first request."
		if set, err := s.gen.ModelSet(inst.ModelSetID); err == nil {
			kind = genKindLabel(set.Kind)
			if set.Kind.PerJob() {
				when = "It loads for each job, and unloads when the job is done."
			}
		}
		row := availableModelRow{ID: inst.ID, PublicName: inst.ID, Kind: kind, NoLoad: true,
			Tooltip: kind + " · " + inst.Name + ". " + when}
		if s.genMgr.IsRunning(inst.ID) {
			row.State = "loaded"
		}
		g.Rows = append(g.Rows, row)
	}
	return g
}

// forkModelGroups is a group per fork in use, with its running instances:
// a stopped fork instance does not answer.
func (s *Server) forkModelGroups() []availableModelGroup {
	if !s.forksEnabled() {
		return nil
	}
	var groups []availableModelGroup
	for _, f := range s.forksInUse() {
		g := availableModelGroup{TabID: forkTabID(f.ID), Label: f.Name}
		for _, inst := range s.forks.Instances() {
			if inst.ForkID != f.ID || s.forkMgr.Status(inst.ID).State != process.StateRunning {
				continue
			}
			g.Rows = append(g.Rows, availableModelRow{ID: inst.ID, PublicName: inst.ID, State: "loaded", NoLoad: true,
				Tooltip: f.Name + " fork instance on its own GPU."})
		}
		groups = append(groups, g)
	}
	return groups
}
