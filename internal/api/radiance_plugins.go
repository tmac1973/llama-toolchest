package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// Radiance's plugin sets (#1076): folders in <models>/rad-plugins/ with
// plugins for models that the Radiance image cannot load. An instance
// names the one it uses.

// radiancePluginRow is one set in the Models page's Radiance panel.
type radiancePluginRow struct {
	radiance.PluginSet
	// UsedBy are the instances that use it, and RollbackOf those that only
	// Roll back gives it to.
	UsedBy, RollbackOf []string
}

// InUse says why the set cannot be deleted; "" when it can.
func (r radiancePluginRow) InUse() string {
	switch {
	case len(r.UsedBy) > 0:
		return fmt.Sprintf("Instance %s uses this set.", r.UsedBy[0])
	case len(r.RollbackOf) > 0:
		return fmt.Sprintf("Roll back of instance %s needs this set. Change the instance again, or delete it, first.", r.RollbackOf[0])
	}
	return ""
}

// Users names the instances of the set for its row.
func (r radiancePluginRow) Users() string {
	users := slices.Clone(r.UsedBy)
	for _, id := range r.RollbackOf {
		users = append(users, id+" (for Roll back)")
	}
	return strings.Join(users, ", ")
}

// radiancePluginRows lists the sets on the disk with their instances.
func (s *Server) radiancePluginRows() []radiancePluginRow {
	cfg := s.cfgCopy()
	var rows []radiancePluginRow
	for _, set := range radiance.ListPluginSets(cfg.ModelsPath()) {
		row := radiancePluginRow{PluginSet: set}
		for _, inst := range s.radiance.Instances() {
			switch {
			case inst.UsesPluginSet(cfg.ModelsPath(), set.Name):
				row.UsedBy = append(row.UsedBy, inst.ID)
			case inst.PrevPlugins == set.Name:
				row.RollbackOf = append(row.RollbackOf, inst.ID)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// handleRadiancePlugins lists the plugin sets; for htmx, the Models page
// section.
func (s *Server) handleRadiancePlugins(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	rows := s.radiancePluginRows()
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "radiance_plugins", rows)
		return
	}
	type setJSON struct {
		Name            string   `json:"name"`
		RadianceVersion string   `json:"radiance_version,omitempty"`
		Build           string   `json:"build,omitempty"`
		SizeBytes       int64    `json:"size_bytes"`
		UsedBy          []string `json:"used_by"`
		RollbackOf      []string `json:"rollback_of"`
	}
	out := []setJSON{}
	for _, row := range rows {
		out = append(out, setJSON{Name: row.Name, RadianceVersion: row.RadianceVersion, Build: row.Build, SizeBytes: row.SizeBytes,
			UsedBy: append([]string{}, row.UsedBy...), RollbackOf: append([]string{}, row.RollbackOf...)})
	}
	respondJSON(w, out)
}

// handleRadiancePluginDelete deletes a plugin set (?name=) that no
// instance uses or needs for Roll back.
func (s *Server) handleRadiancePluginDelete(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	name := r.URL.Query().Get("name")
	if !radiance.ValidPluginSetName(name) {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not the name of a plugin set", name))
		return
	}
	rows := s.radiancePluginRows()
	i := slices.IndexFunc(rows, func(row radiancePluginRow) bool { return row.Name == name })
	if i < 0 {
		answerError(w, r, http.StatusNotFound, fmt.Errorf("there is no plugin set %s", name))
		return
	}
	if why := rows[i].InUse(); why != "" {
		writeInstanceError(w, r, conflictf("%s", why))
		return
	}
	cfg := s.cfgCopy()
	if err := os.RemoveAll(radiance.PluginSetDir(cfg.ModelsPath(), name)); err != nil {
		answerError(w, r, http.StatusInternalServerError, err)
		return
	}
	slog.Info("radiance plugin set deleted", "set", name)
	if !isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.handleRadiancePlugins(w, r)
}

// checkRadiancePluginSet refuses an instance whose plugin set is not on
// the disk.
func (s *Server) checkRadiancePluginSet(inst radiance.Instance) error {
	cfg := s.cfgCopy()
	if err := radiance.CheckPluginSet(cfg.ModelsPath(), inst); err != nil {
		return conflictf("%s", err)
	}
	return nil
}

// checkRadianceBuild refuses a roll back to a build of an image that is not
// on the disk and that the registry does not have any more: the instance
// would stop, and not start again.
func (s *Server) checkRadianceBuild(ctx context.Context, inst radiance.Instance) error {
	if inst.ImageDigest == "" || s.engine == nil {
		return nil
	}
	if ok, err := s.engine.ImageExists(ctx, inst.ImageRef()); err != nil || ok {
		return err
	}
	if _, err := s.radianceDigests.get(ctx, inst.ImageRef(), radianceDigestWait); err != nil {
		return fmt.Errorf("the build %s of %s is not on the disk, and the registry does not give it: %w", shortDigest(inst.ImageDigest), inst.Image, err)
	}
	return nil
}

// checkRadianceRollback refuses a Roll back to inst, an instance with its
// image and plugin set already put back, that could not start. What an
// instance without plugin sets goes back to has run before, so it is not
// checked, and neither is an image that the start pulls first.
func (s *Server) checkRadianceRollback(r *http.Request, inst radiance.Instance) error {
	if err := radiance.Validate(inst); err != nil {
		return err
	}
	if err := s.checkRadiancePluginSet(inst); err != nil {
		return err
	}
	if inst.Plugins == "" && inst.PrevPlugins == "" {
		return nil
	}
	if problems := s.radiancePluginProblems(r.Context(), inst); len(problems) > 0 {
		return conflictf("%s", strings.Join(problems, "\n"))
	}
	return nil
}
