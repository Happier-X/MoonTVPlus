package main

import "testing"

func TestMobileUserActions(t *testing.T) {
	for _, v := range []struct {
		operator, target, name string
		banned                 bool
		actions                string
	}{
		{"admin", "user", "self", false, ""}, {"user", "user", "other", false, ""}, {"admin", "admin", "other", false, ""}, {"owner", "owner", "other", false, ""}, {"owner", "unknown", "other", false, ""},
		{"admin", "user", "other", false, "ban"}, {"admin", "user", "other", true, "unban"}, {"owner", "user", "other", false, "ban setAdmin"}, {"owner", "admin", "other", true, "unban cancelAdmin"},
	} {
		got := ""
		for _, a := range userActions(v.operator, "self", v.target, v.name, v.banned) {
			if got != "" {
				got += " "
			}
			got += a.action
		}
		if got != v.actions {
			t.Fatalf("%+v got %s", v, got)
		}
	}
}
