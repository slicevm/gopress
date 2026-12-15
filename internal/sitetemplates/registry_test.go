package sitetemplates

import (
	"strings"
	"testing"
)

func TestSiteTemplatesRegistry(t *testing.T) {
	all := All()
	if len(all) < 2 {
		t.Fatalf("expected >= 2 registered site templates, got %d", len(all))
	}
	seenPorts := map[int]string{}
	for _, s := range all {
		if s.ID == "" || s.Theme.Slug == "" || len(s.Plugins) == 0 || len(s.Routes) == 0 {
			t.Fatalf("incomplete template spec: %+v", s)
		}
		if prev, dup := seenPorts[s.GoPressPort]; dup {
			t.Fatalf("duplicate GoPressPort %d on %s and %s", s.GoPressPort, prev, s.ID)
		}
		seenPorts[s.GoPressPort] = s.ID
		if prev, dup := seenPorts[s.OraclePort]; dup {
			t.Fatalf("duplicate OraclePort %d on %s and %s", s.OraclePort, prev, s.ID)
		}
		seenPorts[s.OraclePort] = s.ID

		sql := s.SeedSQL(s.OldSiteURL, DefaultAdminHash)
		if !strings.Contains(sql, s.OldSiteURL) || !strings.Contains(sql, s.Theme.Slug) {
			t.Fatalf("SeedSQL for %s missing expected oldURL or theme slug", s.ID)
		}
	}
}
