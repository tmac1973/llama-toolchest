package api

// storeNotices are the reasons the settings stores of the features that
// are on do not save: a file that could not be read or parsed, or that a
// newer version wrote. The store keeps what it read and refuses changes
// with the same reason. All are logged at startup; the Server and Models
// pages show the generation and fork ones at the top, as the Builds page
// does for its own files, while the endpoints card and the Radiance
// section show their own. A refused change of a managed instance gives its
// reason.
func (s *Server) storeNotices(all bool) []string {
	cfg := s.cfgCopy()
	var out []string
	add := func(reason string) {
		if reason != "" {
			out = append(out, reason)
		}
	}
	if cfg.GenerationEnabled && s.gen != nil {
		add(s.gen.ReadOnlyReason())
	}
	if cfg.ForksEnabled && s.forks != nil {
		add(s.forks.ReadOnlyReason())
	}
	if all {
		if s.endpoints != nil {
			add(s.endpoints.ReadOnlyReason())
		}
		if s.radianceEnabled() {
			add(s.radiance.ReadOnlyReason())
		}
		for _, e := range s.managedEngines() {
			if e.enabled() {
				add(e.readOnlyReason())
			}
		}
	}
	return out
}
