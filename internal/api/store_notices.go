package api

// storeNotices are the reasons the settings stores of the features that
// are on do not save: a file that could not be read or parsed, or that a
// newer version wrote. The store keeps what it read and refuses changes
// with the same reason. All are logged at startup; the Server and Models
// pages show the generation and fork ones at the top, as the Builds page
// does for its own files, while the endpoints card and the Radiance
// section show their own. A refused change of a Basalt instance gives its
// reason.
func (s *Server) storeNotices(all bool) []string {
	cfg := s.cfgCopy()
	var out []string
	add := func(on bool, store interface{ ReadOnlyReason() string }) {
		if on {
			if r := store.ReadOnlyReason(); r != "" {
				out = append(out, r)
			}
		}
	}
	add(cfg.GenerationEnabled && s.gen != nil, s.gen)
	add(cfg.ForksEnabled && s.forks != nil, s.forks)
	if all {
		add(s.endpoints != nil, s.endpoints)
		add(s.radianceEnabled() && s.radiance != nil, s.radiance)
		add(s.basaltEnabled(), s.basalt)
	}
	return out
}
