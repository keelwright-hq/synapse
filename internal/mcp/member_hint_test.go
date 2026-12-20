package mcpserver

import "testing"

func TestMemberNames(t *testing.T) {
	mn := newMemberNames(map[string]string{
		"webapp":       "/ws/src/WebApp",
		"web-app":      "/ws/src/web-app",
		"ordering-api": "/ws/src/Ordering.API",
		"basket":       "/ws/src/Ordering.Api", // folder clashes with ordering-api's member name
	})
	for q, want := range map[string]string{
		"webapp:CheckoutAsync":      "", // webapp and web-app share a key: neither
		"Ordering.API.CreateOrder":  "ordering-api",
		"ordering-api:CreateOrder":  "ordering-api",
		"basket:Add":                "basket",
		"CatalogService.GetItems":   "",
		"GET /api/orders":           "",
		"repo://webapp/x.cs#type:X": "",
		"std::vector":               "",
	} {
		got, _, _ := mn.split(q)
		if got != want {
			t.Errorf("split(%q) member = %q, want %q", q, got, want)
		}
	}
}
