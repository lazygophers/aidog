package mgmt

import (
	"encoding/json"
	"log/slog"
)

// Invoke runs a command for the desktop window, in process: no HTTP gate (the auth_token never
// shows a login page there) and no secret masking or restoring, as Tauri IPC. It returns the JSON
// of the result, or of the reject value when ok is false.
func (s *Server) Invoke(name string, body []byte) (ok bool, reply []byte) {
	fail := func(v any) (bool, []byte) {
		b, _ := encode(v)
		return false, b
	}
	c, found := s.commands[name]
	if !found {
		return fail("Command " + name + " not found")
	}
	// The three secret exporting commands have no body yet.
	if c.Run == nil {
		return fail("Command " + name + " is not wired into the desktop shell yet")
	}
	args, valid := decodeJSON(body)
	if !valid {
		return fail("invalid arguments")
	}
	if c.Ordered {
		args = json.RawMessage(body)
	}
	out, err := c.Run(args)
	if err != nil {
		slog.Error("command failed", "command", name, "error", err)
		if e, isError := err.(*Error); isError {
			return fail(e.Body)
		}
		return fail(err.Error())
	}
	b, err := encode(out)
	if err != nil {
		return fail("failed to serialize command result")
	}
	return true, b
}
