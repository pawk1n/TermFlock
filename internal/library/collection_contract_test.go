package library

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func mustCollect(t *testing.T, s *Store, req CollectionRequest) CollectionResult {
	t.Helper()
	result, err := s.Collections(req)
	if err != nil || result.Items == nil || (req.Action == ActionSave) != (result.SavedID > 0) {
		t.Fatalf("%s/%s: result=%+v, err=%v", req.Kind, req.Action, result, err)
	}
	return result
}

func TestCollectionPersistenceAndWireFormat(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "connections.db")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s != nil {
			s.Close()
		}
	})
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	cmd := CollectionRequest{Kind: KindCommands, Action: ActionSave, Name: " Логи ", Folder: " Ops ", Text: "logs {{app}}"}
	cmd.ID = mustCollect(t, s, cmd).SavedID
	cmd.Text = "logs --service {{app}}"
	if result := mustCollect(t, s, cmd); result.SavedID != cmd.ID || len(result.Items) != 1 {
		t.Fatalf("edit: %+v", result)
	}
	var layout CollectionRequest
	err = json.Unmarshal([]byte(`{"kind":"layouts","action":"save","name":"Дежурство","layout":{"current":0,
		"tabs":[{"focused":1,"tree":{"kind":"split","direction":"down","ratio":0.34,
		"first":{"kind":"pane","profileId":7,"draft":"unused"},"second":{"kind":"pane","profileId":0}}}]}}`), &layout)
	if err != nil {
		t.Fatal(err)
	}
	layout.ID = mustCollect(t, s, layout).SavedID
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != version {
		t.Fatalf("user_version: %d -> %d, %v", version, got, err)
	}
	commands := mustCollect(t, s, CollectionRequest{Kind: KindCommands, Action: ActionList})
	if len(commands.Items) != 1 || commands.Items[0].Text != cmd.Text ||
		commands.Items[0].Name != "Логи" || commands.Items[0].Folder != "Ops" {
		t.Fatalf("commands: %+v", commands)
	}
	layouts := mustCollect(t, s, CollectionRequest{Kind: KindLayouts, Action: ActionList})
	data, err := json.Marshal(layouts)
	if err != nil || len(layouts.Items) != 1 || strings.Contains(string(data), "unused") ||
		!strings.Contains(string(data), `"second":{"kind":"pane","profileId":0}`) ||
		!strings.Contains(string(data), `"ratio":0.34`) || !strings.Contains(string(data), `"focused":1`) {
		t.Fatalf("layout: %s, %v", data, err)
	}
	for _, req := range []CollectionRequest{cmd, layout} {
		req.Action = ActionDelete
		if result := mustCollect(t, s, req); len(result.Items) != 0 {
			t.Fatalf("delete: %+v", result)
		}
		if _, err := s.Collections(req); err == nil {
			t.Fatal("repeated delete accepted")
		}
	}
}

func TestBookmarkPathAndProfileIdentity(t *testing.T) {
	t.Parallel()
	s := open(t)
	p := profile("First", "first.test")
	p.ID = apply(t, s, Request{Action: ActionSaveProfile, Profile: p}).SavedID
	other := apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("Second", "second.test")}).SavedID
	req := CollectionRequest{Kind: KindBookmarks, Action: ActionSave, ProfileID: p.ID, Path: "/srv/app "}
	saved := mustCollect(t, s, req)
	if len(saved.Items) != 1 || saved.Items[0].Path != req.Path {
		t.Fatalf("bookmark must preserve trailing space: %+v", saved)
	}
	if _, err := s.Collections(req); err == nil {
		t.Fatal("duplicate path accepted")
	}
	req.ProfileID = other
	mustCollect(t, s, req)
	if _, err := s.Collections(CollectionRequest{Kind: KindBookmarks, Action: ActionDelete, ProfileID: other, ID: saved.SavedID}); err == nil {
		t.Fatal("cross-profile delete accepted")
	}
	count := func(id int64, want int) {
		t.Helper()
		list := mustCollect(t, s, CollectionRequest{Action: ActionList, Kind: KindBookmarks, ProfileID: id})
		if len(list.Items) != want {
			t.Fatalf("profile %d: got %d, want %d", id, len(list.Items), want)
		}
	}
	p.Name = "Renamed"
	apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	count(p.ID, 1)
	p.Port++
	apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	count(p.ID, 0)
	count(other, 1)
	apply(t, s, Request{Action: ActionDeleteProfile, ID: other})
	count(other, 0)
	if _, err := s.Collections(req); err == nil {
		t.Fatal("saved bookmark for deleted profile")
	}
}

func TestCollectionInputBoundaries(t *testing.T) {
	t.Parallel()
	s := open(t)
	for name, req := range map[string]CollectionRequest{
		"multiline":     {Kind: KindCommands, Text: "date\r\npwd"},
		"escape":        {Kind: KindCommands, Text: "abc\x1b"},
		"over bytes":    {Kind: KindCommands, Text: strings.Repeat("я", 4097)},
		"bad focus":     {Kind: KindLayouts, Layout: SavedLayout{Tabs: []SavedTab{{Focused: 1, Tree: Tree{Kind: TreePane}}}}},
		"missing child": {Kind: KindLayouts, Layout: SavedLayout{Tabs: []SavedTab{{Tree: Tree{Kind: TreeSplit, Direction: DirectionRight, Ratio: .5}}}}},
		"no profile":    {Kind: KindBookmarks, Path: "/home"},
		"unknown":       {Kind: "other"},
	} {
		t.Run(name, func(t *testing.T) {
			req.Action, req.Name = ActionSave, "Test"
			if _, err := s.Collections(req); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}
