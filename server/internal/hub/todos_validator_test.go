package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
)

// The merged to-dos list carries a validator: the same list again answers 304 with no body, a changed one 200 with a
// new tag, an error no tag (#9590).
func TestTodosListValidator(t *testing.T) {
	answers := func(title string, status int) []listAnswer {
		return []listAnswer{{id: "assistant", status: status, header: http.Header{"Content-Type": {"application/json"}},
			body: []byte(`{"todos":[{"id":"todo_example","title":"` + title + `"}]}`)}}
	}
	get := func(inm string, a []listAnswer) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/todos", nil)
		if inm != "" {
			r.Header.Set("If-None-Match", inm)
		}
		w := httptest.NewRecorder()
		writeTaggedList(w, r, "todos", a, todoListSums(a))
		return w
	}

	first := get("", answers("a", http.StatusOK))
	tag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || !strings.HasPrefix(tag, `W/"t1-`) || !strings.Contains(first.Body.String(), `"manager":"assistant"`) {
		t.Fatalf("first: %d %q %s", first.Code, tag, first.Body)
	}
	same := get(tag, answers("a", http.StatusOK))
	if same.Code != http.StatusNotModified || same.Body.Len() != 0 || same.Header().Get("ETag") != tag {
		t.Fatalf("the same list: %d %q %d bytes, want 304 with its tag and no body", same.Code, same.Header().Get("ETag"), same.Body.Len())
	}
	if strong := get(strings.TrimPrefix(tag, "W/"), answers("a", http.StatusOK)); strong.Code != http.StatusNotModified {
		t.Fatalf("a tag sent without W/: %d, want 304 (weak comparison)", strong.Code)
	}
	changed := get(tag, answers("b", http.StatusOK))
	if changed.Code != http.StatusOK || changed.Header().Get("ETag") == tag || changed.Body.Len() == 0 {
		t.Fatalf("a changed list: %d %q", changed.Code, changed.Header().Get("ETag"))
	}
	failed := get(tag, answers("a", http.StatusServiceUnavailable))
	if failed.Code != http.StatusServiceUnavailable || failed.Header().Get("ETag") != "" {
		t.Fatalf("an error: %d %q, want 503 and no tag", failed.Code, failed.Header().Get("ETag"))
	}
}

// A manager that ignores fields=list can share a list with a manager that projects its rows (#22313).
func TestTodosListFieldsMixedManagers(t *testing.T) {
	const current, legacy = assistantwire.AssistantID, "m-older"
	h := newTestHub(t)
	h.bus.mu.Lock()
	h.bus.current = map[string]*busConn{legacy: {presence: busPresence{ID: legacy, Role: bus.RoleManager}}}
	h.bus.mu.Unlock()
	get := func(fields, tag string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/todos?closed_limit=1"+fields, nil)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		h.mergeList(w, r, "todos", func(w http.ResponseWriter, asked *http.Request, id string) {
			if asked.URL.RawQuery != r.URL.RawQuery || asked.Header.Get("If-None-Match") != "" {
				t.Errorf("manager %s received query %q and validator %q", id, asked.URL.RawQuery, asked.Header.Get("If-None-Match"))
			}
			w.Header().Set("Content-Type", "application/json")
			switch id {
			case current:
				row := `{"id":"todo_new","notes":"First line\nMore notes"}`
				if asked.URL.Query().Get("fields") == "list" {
					row = `{"id":"todo_new","notes_preview":"First line","brief":{"request":{"text":"New request"}}}`
				}
				_, _ = w.Write([]byte(`{"todos":[` + row + `],"closed_has_more":true,"closed_next_cursor":"new-cursor","counts":{"open":1}}`))
			case legacy:
				_, _ = w.Write([]byte(`{"todos":[{"id":"todo_old","notes":"Old first line\nOld details","brief":{"log":[]}}],"closed_has_more":true,"closed_next_cursor":"old-cursor","counts":{"open":2}}`))
			default:
				t.Fatalf("unexpected manager %s", id)
			}
		})
		return w
	}
	full := get("", "")
	fullTag := full.Header().Get("ETag")
	if full.Code != http.StatusOK || fullTag == "" {
		t.Fatalf("full list: %d, tag %q", full.Code, fullTag)
	}
	mixed := get("&fields=list", fullTag)
	if mixed.Code != http.StatusOK {
		t.Fatalf("mixed list with full validator: %d %s", mixed.Code, mixed.Body)
	}
	var out struct {
		Todos         []map[string]any                          `json:"todos"`
		Counts        assistantwire.TodoCounts                  `json:"counts"`
		ClosedCursors map[string]assistantwire.TodoClosedCursor `json:"closed_cursors"`
	}
	if err := json.Unmarshal(mixed.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Todos) != 2 || out.Todos[0]["manager"] != current || out.Todos[0]["notes_preview"] != "First line" ||
		out.Todos[0]["notes"] != nil || out.Todos[1]["manager"] != legacy || out.Todos[1]["notes"] != "Old first line\nOld details" ||
		out.Todos[1]["notes_preview"] != nil || out.Todos[1]["brief"] == nil {
		t.Fatalf("merged rows: %v", out.Todos)
	}
	if h.todoOwner("todo_new") != current || h.todoOwner("todo_old") != legacy {
		t.Fatal("the hub did not register both row owners")
	}
	if out.Counts.Open != 3 || len(out.ClosedCursors) != 2 ||
		out.ClosedCursors[current] != (assistantwire.TodoClosedCursor{NextCursor: "new-cursor", HasMore: true}) ||
		out.ClosedCursors[legacy] != (assistantwire.TodoClosedCursor{NextCursor: "old-cursor", HasMore: true}) {
		t.Fatalf("wrong merged counts or closed cursors: %+v", out)
	}
	sum := sha256.Sum256(mixed.Body.Bytes())
	tag := mixed.Header().Get("ETag")
	if tag == fullTag || tag != `W/"t1-`+hex.EncodeToString(sum[:16])+`"` {
		t.Fatalf("wrong tag for merged bytes: %q, full tag %q", tag, fullTag)
	}
	if again := get("&fields=list", tag); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("same mixed list: %d %s", again.Code, again.Body)
	}
}
