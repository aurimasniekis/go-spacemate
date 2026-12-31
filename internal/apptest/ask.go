package apptest

// What tests of asking a project's space need on every platform.

// Exec changes the database, for what no operation of the API does.
func (s *Server) Exec(query string, args ...any) {
	s.tb.Helper()
	if _, err := s.Store.Write().ExecContext(s.tb.Context(), query, args...); err != nil {
		s.tb.Fatal(err)
	}
}

// Value returns the only value of a query as text; empty: there is none.
func (s *Server) Value(query string, args ...any) (v string) {
	s.tb.Helper()
	if err := s.Store.Read().QueryRowContext(s.tb.Context(), `SELECT coalesce((`+query+`), '')`, args...).Scan(&v); err != nil {
		s.tb.Fatal(query, err)
	}
	return v
}

// Person creates an account that has an identity on a platform. With a space it
// is a member of it.
func (s *Server) Person(admin *Client, username, space, platform, installation, externalID string) {
	s.tb.Helper()
	var u struct{ ID string }
	admin.Want(201, "POST", "/api/v1/users", map[string]any{"username": username, "roles": []string{"viewer"}}, &u)
	if space != "" {
		admin.Want(204, "PUT", "/api/v1/spaces/"+space+"/members/"+u.ID, map[string]string{"role": "contributor"}, nil)
	}
	s.Exec(`INSERT INTO external_identities (id, platform, installation, external_id, display_name, user_id, linked_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 1, 1, 1)`,
		"idn_"+username, platform, installation, externalID, username, u.ID)
}
