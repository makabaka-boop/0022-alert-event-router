package rule

import (
	"testing"

	"alert-event-router/internal/model"
)

func TestMatchSource(t *testing.T) {
	r := &model.Route{Enabled: true, SourceMatch: "app", LevelMatch: []string{"ERROR"}, TagMatch: map[string]string{}}
	if !Match(r, "app", "ERROR", nil) {
		t.Fatal("expected exact source match")
	}
	if Match(r, "other", "ERROR", nil) {
		t.Fatal("expected no match for different source")
	}
	r.SourceMatch = "*"
	if !Match(r, "anything", "ERROR", nil) {
		t.Fatal("expected wildcard source match")
	}
}

func TestMatchLevelsAndTags(t *testing.T) {
	r := &model.Route{Enabled: true, SourceMatch: "*", LevelMatch: []string{"ERROR", "CRITICAL"}, TagMatch: map[string]string{"env": "prod"}}
	if !Match(r, "s", "critical", map[string]string{"env": "prod", "x": "y"}) {
		t.Fatal("expected case-insensitive level and tag match")
	}
	if Match(r, "s", "WARN", map[string]string{"env": "prod"}) {
		t.Fatal("expected no match for unlisted level")
	}
	if Match(r, "s", "ERROR", map[string]string{"env": "dev"}) {
		t.Fatal("expected no match for missing tag")
	}
}

func TestSelectPriority(t *testing.T) {
	routes := []model.Route{
		{ID: 1, Enabled: true, Priority: 1, SourceMatch: "*", LevelMatch: []string{"ERROR"}},
		{ID: 2, Enabled: true, Priority: 10, SourceMatch: "*", LevelMatch: []string{"ERROR"}},
	}
	best := Select(routes, "s", "ERROR", nil)
	if best == nil || best.ID != 2 {
		t.Fatalf("expected highest priority route, got %+v", best)
	}
}

func TestSelectDisabled(t *testing.T) {
	routes := []model.Route{
		{ID: 1, Enabled: false, Priority: 10, SourceMatch: "*", LevelMatch: []string{"ERROR"}},
	}
	if Select(routes, "s", "ERROR", nil) != nil {
		t.Fatal("expected nil for disabled route")
	}
}

func TestValidateConflicts(t *testing.T) {
	if err := Validate(&model.Route{Name: "", SourceMatch: "*", LevelMatch: []string{"E"}}); err == nil {
		t.Fatal("expected empty name error")
	}
	if err := Validate(&model.Route{Name: "r", SourceMatch: "*"}); err == nil {
		t.Fatal("expected empty levels error")
	}
	if err := Validate(&model.Route{Name: "r", SourceMatch: "*", LevelMatch: []string{"E", "E"}}); err == nil {
		t.Fatal("expected duplicate level error")
	}
}
