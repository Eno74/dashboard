package hackathons

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

const sampleRequest = "12345678-1234-4abc-8123-123456789abc"

func TestSubmissionCommand(t *testing.T) {
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/command")
	t.Setenv("DASHBOARD_STATUS_EMAIL", "a@example.com")
	f, h := newFakeHarness(t, false)
	doc := harnessFixture(t)
	e := entryWith("sample", "Sample", "awaiting_approval")
	e["request_token"], e["approval_eligible"] = "opaque", true
	addEntry(doc, e)
	f.export(doc, 0)
	f.pull(0)
	f.clock = f.clock.Add(2 * time.Minute)
	path := filepath.Join(f.dir, "calls")
	script := fmt.Sprintf("#!/bin/sh\ncat >> %q\necho >> %q\necho '%s'\n", path, path, `{"version":1,"request_id":"`+sampleRequest+`","ok":true,"code":"ok","message":"접수했습니다.","state":null}`)
	if err := os.WriteFile(f.s.harness.command, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	c := Command{RequestID: sampleRequest, ID: "sample", Action: "approve_submit", Text: "  승인합니다.\n원문 그대로  ", Expected: "obsolete"}
	const endpoint = "/api/contest-harness/commands"
	post := func() CommandResult {
		raw, _ := json.Marshal(c)
		var r CommandResult
		if err := json.Unmarshal([]byte(testutil.Body(t, h, "POST", endpoint, string(raw), 200)), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := post(); r.Code != "stale_request" {
		t.Fatal(r)
	}
	c.Expected = "opaque"
	other := testutil.AsUser(f.s.routes(), testutil.AddUser(t, f.s.db, "other", "other@example.com"))
	raw, _ := json.Marshal(c)
	testutil.Expect(t, testutil.Do(other, "POST", endpoint, string(raw)), 403)
	for range 2 {
		if r := post(); r.Code != "ok" || !r.OK {
			t.Fatal(r)
		}
	}
	// Model a command which started long before its reply arrived.
	if _, err := f.s.db.Exec("UPDATE harness_commands SET created_at=created_at-60000 WHERE request_id=?", c.RequestID); err != nil {
		t.Fatal(err)
	}
	c.RequestID = "abc45678-1234-4abc-8123-123456789abc"
	if r := post(); !r.OK || r.RequestID != c.RequestID {
		t.Fatal("rapid second press", r)
	}
	calls, err := os.ReadFile(path)
	var got Command
	if err != nil || json.Unmarshal(calls, &got) != nil || got.By != "dashboard:a@example.com" || got.Text != c.Text || got.Expected != c.Expected || got.Version != 1 {
		t.Fatal("expected one literal approval request")
	}
	select {
	case <-f.s.harness.wake:
	default:
		t.Fatal("no refresh requested")
	}
	f.s.commands.mu.Lock()
	f.s.commands.active["sample"] = true
	f.s.commands.mu.Unlock()
	if r := post(); r.Code != "busy" {
		t.Fatal(r)
	}
}
func TestCommandContract(t *testing.T) {
	c := Command{RequestID: sampleRequest, ID: "contest", Action: "answer", Text: "ok"}
	for _, mutate := range []func(*Command){func(c *Command) { c.ID = "../contest" }, func(c *Command) { c.RequestID = "123" }, func(c *Command) { c.Action = "other" }, func(c *Command) { c.Concept = 1 }, func(c *Command) { c.Expected = "token" }, func(c *Command) { c.Text = strings.Repeat("한", 4001) }} {
		bad := c
		mutate(&bad)
		if validCommand(bad) {
			t.Fatal("accepted invalid command")
		}
	}
}
func TestGateCooldownAndResponseValidation(t *testing.T) {
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/key")
	f, _ := newFakeHarness(t, false)
	c := Command{RequestID: sampleRequest, ID: "all", Action: "gate", By: "discord:123"}
	f.export(map[string]any{"version": 1, "request_id": c.RequestID, "ok": false, "code": "capacity", "message": "사용량 제한입니다.", "state": nil}, 1)
	if r := f.s.ExecuteCommand(context.Background(), c); r.Code != "capacity" {
		t.Fatal(r)
	}
	c.RequestID = "12345678-1234-4abc-8123-123456789abd"
	if r := f.s.ExecuteCommand(context.Background(), c); r.Code != "busy" {
		t.Fatal(r)
	}
	c.Action = "launch"
	c.ID = "sample"
	if r := f.s.ExecuteCommand(context.Background(), c); r.Code != "harness_error" {
		t.Fatal("accepted mismatched response")
	}
}

func TestStopCommands(t *testing.T) {
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/command")
	t.Setenv("DASHBOARD_STATUS_EMAIL", "a@example.com")
	f, owner := newFakeHarness(t, false)
	other := testutil.AsUser(f.s.routes(), testutil.AddUser(t, f.s.db, "other", "other@example.com"))
	const endpoint = "/api/contest-harness/commands"
	for i, action := range []string{"stop", "stop_all", "resume_all", "stop_all"} {
		id := "all"
		if action == "stop" {
			id = "sample"
		}
		c := Command{ID: id, Action: action, RequestID: fmt.Sprintf("12345678-1234-4abc-8123-%012d", i)}
		raw, _ := json.Marshal(c)
		testutil.Expect(t, testutil.Do(other, "POST", endpoint, string(raw)), 403)
		path := filepath.Join(f.dir, "wire")
		reply := CommandResult{Version: 1, RequestID: c.RequestID, OK: true, Code: "ok", Message: "접수했습니다."}
		out, _ := json.Marshal(reply)
		if err := os.WriteFile(f.s.harness.command, []byte(fmt.Sprintf("#!/bin/sh\ncat > %q\necho '%s'\n", path, out)), 0755); err != nil {
			t.Fatal(err)
		}
		var result CommandResult
		if err := json.Unmarshal([]byte(testutil.Body(t, owner, "POST", endpoint, string(raw), 200)), &result); err != nil || !result.OK {
			t.Fatal(result, err)
		}
		got, err := os.ReadFile(path)
		var wire Command
		c.Version, c.By = 1, "dashboard:a@example.com"
		if err != nil || json.Unmarshal(got, &wire) != nil || wire != c {
			t.Fatal("incorrect VM request", wire)
		}
		if action != "stop" {
			view, err := f.s.readHarness(context.Background())
			if err != nil || view.NewWorkFrozen == nil || *view.NewWorkFrozen != (action == "stop_all") {
				t.Fatal("incorrect freeze status", err)
			}
		}
	}
}
