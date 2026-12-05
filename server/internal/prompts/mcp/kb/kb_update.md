Write settled facts to the KB. Projects: fields below (dirs: `<machine>:<path>` links Agents); merge_into folds a duplicate, unmerge reverses it, each alone. Other kinds take annotations (chats/people: communication_style); recordings (phone-owned) only tags, pinned, projects; topics only name, note, aliases, tags. Explicit tags beat automatic ones. remove_* (ids) permanently unlinks that link. At user's word only: parent ("" = top level); milestone adds (no id), edits or removes (id, remove); result has undo. project_mode/source_urls: reference-only keeps pointers/aliases, details stay at source; full alone restores detail writes.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["kind", "id"],
  "properties": {
    "kind": {
      "type": "string",
      "enum": ["projects", "chats", "people", "docs", "meetings", "events", "recordings", "topics"]
    },
    "id": {
      "type": "string",
      "description": "id or project name (creates if new)"
    },
    "merge_into": {
      "type": "string",
      "description": "projects: fold into slug or name"
    },
    "unmerge": {
      "type": "boolean",
      "description": "projects: undo merge"
    },
    "parent": {
      "type": "string"
    },
    "milestone": {
      "type": "object",
      "properties": {
        "id": { "type": "string" },
        "title": { "type": "string" },
        "target": { "type": "string", "description": "YYYY-MM-DD" },
        "state": { "type": "string", "enum": ["open", "accepted", "not_accepted"] },
        "remove": { "type": "boolean" }
      }
    },
    "name": {
      "type": "string"
    },
    "project_kind": {
      "type": "string",
      "enum": ["short", "long"]
    },
    "project_mode": {
      "type": "string",
      "enum": ["full", "reference-only"],
      "description": "user-directed"
    },
    "source_urls": {
      "type": "array",
      "items": { "type": "string" },
      "description": "user-directed; replace; [] clears"
    },
    "status": {
      "type": "string",
      "enum": ["active", "paused", "done"]
    },
    "goal": {
      "type": "string"
    },
    "my_role": {
      "type": "string"
    },
    "note": {
      "type": "string"
    },
    "communication_style": {
      "type": "string",
      "description": "chats/people: owner tone; \"\" clears"
    },
    "importance": {
      "type": "string",
      "enum": ["P0", "P1", "P2", "P3"]
    },
    "relevance": {
      "type": "integer"
    },
    "tags": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "summary": {
      "type": "string",
      "description": "replaces summary.md"
    },
    "log": {
      "type": "string",
      "description": "one line appended to project timeline"
    },
    "aliases": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "remove_aliases": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "projects: drop wrong or generic aliases"
    },
    "chats": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "remove_chats": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "people": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "remove_people": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "dirs": {
      "type": "array",
      "items": {
        "type": "string"
      }
    },
    "projects": {
      "type": "array",
      "items": {
        "type": "string"
      }
    }
  }
}
```
