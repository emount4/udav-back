package request

import (
	"net/http"
	"net/url"
	"strings"
)

type Origins map[string]struct{}

func AllowedOrigins(values []string) Origins {
	origins := make(Origins, len(values))
	for _, raw := range values {
		origin, err := url.Parse(raw)
		if err == nil && (origin.Scheme == "https" || origin.Scheme == "http") && origin.Hostname() != "" &&
			origin.User == nil && origin.Path == "" && !origin.ForceQuery && origin.RawQuery == "" && origin.Fragment == "" &&
			!strings.ContainsAny(raw, "*?#") {
			origins[raw] = struct{}{}
		}
	}
	return origins
}

func (origins Origins) Allows(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) != 1 {
		return false
	}
	_, ok := origins[values[0]]
	return ok
}
