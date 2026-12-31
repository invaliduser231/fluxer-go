package fluxer

import "strings"

// routeWords are the fixed segments that stand where other routes have an ID.
var routeWords = map[string]bool{
	"@me": true, "bot": true, "bulk-delete": true, "bulk-delete-mine": true, "purge": true, "pins": true, "ack": true,
	"member-counts": true, "hoist-positions": true, "bulk": true, "clone": true, "complete": true, "abort": true,
	"active": true, "search": true, "archived": true, "refresh-urls": true, "preload-messages": true, "messages": true,
	"check-tag": true, "categories": true, "guilds": true, "badges": true, "fluxer-voice": true, "logout": true,
}

// MetricRoute reduces a route such as "GET /channels/123/messages" to a label
// with few distinct values, here "GET /channels/:id/messages", for use in
// metrics. Segments in ID positions become :id unless they are a fixed part of
// the route such as @me or bulk-delete, unexpected resource names become :?, and
// paths with more than eight segments are cut off with "…". Client.Observe
// receives routes in this form.
func MetricRoute(route string) string {
	method, path, _ := strings.Cut(route, " ")
	parts := strings.Split(path, "/")
	if len(parts) > 9 {
		parts = append(parts[:9], "…")
	}
	for i, p := range parts {
		switch {
		case i == 0 || p == "…":
		case i%2 == 1 && !isWord(p):
			parts[i] = ":?"
		case i%2 == 0 && !routeWords[p]:
			parts[i] = ":id"
		}
	}
	return method + " " + strings.Join(parts, "/")
}

func isWord(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '-' && r != '@' {
			return false
		}
	}
	return true
}
