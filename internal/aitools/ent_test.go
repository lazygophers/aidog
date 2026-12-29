package aitools

import (
	"fmt"
	"testing"
)

// The upsert by name keeps the creation time and description, as the SQL it replaced did.
func TestServerUpsertKeepsColumns(t *testing.T) {
	_, d := sandbox(t)
	row := mcpRow{name: "b", transport: "stdio", argsJSON: "[]", envJSON: "{}", headersJSON: "{}", created: 1, updated: 1, description: "first"}
	must(t, upsertServer(d, row))
	row.transport, row.created, row.updated, row.description, row.command = "http", 2, 2, "second", "c"
	must(t, upsertServer(d, row))
	row.name = "a"
	must(t, upsertServer(d, row))
	got, err := listServers(d)
	must(t, err)
	var s []string
	for _, r := range got {
		s = append(s, fmt.Sprint(r.name, " ", r.transport, " ", r.command, " ", r.created, " ", r.updated, " ", r.description, " ", r.envJSON))
	}
	if fmt.Sprint(s) != "[a http c 2 2 second {} b http c 1 2 first {}]" {
		t.Error(s)
	}
	if McpSetDescription(d, "nobody", "x") == nil {
		t.Error("a missing server is reported")
	}
}
