package mgmt

// Route is a management path the headless kernel adds outside the command table (Rust
// update::install_routes): no argument is read, the reply is JSON. They are not commands: the desktop
// shell and aidog_rpc's table do not have them, so they stay out of the table check-go-rpc.mjs reads.
type Route func() (status int, body any)

// route answers name from Routes, 404 when the shell added none.
func (s *Server) route(name string) response {
	run := s.Routes[name]
	if run == nil {
		return response{status: 404}
	}
	status, body := run()
	b, err := encode(body)
	if err != nil {
		return response{status: 500}
	}
	return jsonResponse(status, string(b))
}
