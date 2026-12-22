package convert

// DroppedServerTools names the server-side tools that have no counterpart on wire.
func (r *Request) DroppedServerTools(wire string) (out []string) {
	for _, t := range r.Tools {
		if t.serverTool() && t.nativeServerTool(wire) == "" {
			out = append(out, t.Name)
		}
	}
	return out
}
