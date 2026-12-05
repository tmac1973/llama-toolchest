package api

import (
	"context"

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
// llama.cpp, in the engine tab order: Generation, Radiance, each fork,
// Endpoints. Engines that serve nothing now are left out.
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
	ep := availableModelGroup{TabID: tabEndpoints, Label: engineTabLabels[tabEndpoints]}
	for _, m := range upstream {
		row := availableModelRow{ID: m.Name, PublicName: m.Name, NoLoad: true, State: upstreamRowState(m)}
		if m.Kind == upstreamRadiance {
			row.Tooltip = "Radiance instance " + m.Radiance.ID + ". Radiance loads and parks its models itself."
			rad.Rows = append(rad.Rows, row)
		} else {
			row.Tooltip = "External endpoint " + m.Endpoint.ID + "."
			ep.Rows = append(ep.Rows, row)
		}
	}
	add(rad)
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

// genModelGroup lists the generation instances clients can call: enabled
// and measured. One that is stopped starts on its first request.
func (s *Server) genModelGroup() availableModelGroup {
	g := availableModelGroup{TabID: tabGeneration, Label: engineTabLabels[tabGeneration]}
	if !s.generationOn() || s.gen == nil {
		return g
	}
	for _, inst := range s.gen.Instances() {
		if !inst.Enabled || inst.ReservedMiB == 0 {
			continue
		}
		kind := "image"
		if set, err := s.gen.ModelSet(inst.ModelSetID); err == nil {
			kind = genKindLabel(set.Kind)
		}
		row := availableModelRow{ID: inst.ID, PublicName: inst.ID, Kind: kind, NoLoad: true,
			Tooltip: kind + " · " + inst.Name + ". A stopped instance starts on its first request."}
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
	if !s.forksOn() || s.forks == nil {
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
