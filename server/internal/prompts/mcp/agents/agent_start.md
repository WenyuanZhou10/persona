Start a development Agent with a directory and first prompt. Check machines_list. Returns the session ID. A failed launcher check may move the Agent and its home-relative path. The receipt names the machine. Claude-family launchers and Paseo Auto Accept use bypassPermissions. TRAE CLI takes model and effort overrides. Omp takes no effort.

Send to the existing Agent, or replace it using task_plan with continues. Separate work needs distinct_from (todo_id and reason).

The launcher decides the agent: Claude Code's starts Claude Code; pi or cursor (or one listed as that agent) starts pi or the Cursor CLI in a herdr pane with the model you give; agy starts the Antigravity CLI on the computer's companion when connected, else in a pane. Those three take no permission mode and no ultracode; their effort is their own.

For parallel work, worktree.branch uses the machine engine to create a visible checkout. Never ask the Agent to run git worktree add. Existing branches are checked out, new ones start at the workspace HEAD, and a branch checked out elsewhere is refused.

Claude Code only: `secret_env` maps variable names to secret references (e.g. `op://vault/item/field`), never values. The owner approves before launch; values reach only this Agent on a connected computer. The receipt lists the grant status. Tell the Agent the names, never ask it to print values.

Give `ultracode: true` for a large task: one that spans many files or needs checking from several angles (design, tests, review). Claude Code then runs every substantial step as a multi-agent workflow: slower and costlier: off for small work. Do not write the word "ultracode" into the prompt instead. Claude Code 2.1.284+ on a current node only; otherwise it starts without it and the answer says so. Once Claude Code confirms it, agents_list shows `ultracode=on`. In a conversation an organization policy keeps read-only, the call is refused with its reason: do not retry.{{template "shared/mcp_language" .}}

`wait_seconds` observes up to 50 seconds after dispatch, appending `Inline observation` JSON: `completed`(this input's `reply`), `question`(pending `interaction_id`), `timeout`/`cancelled`/`unavailable`/`interrupted`/`failed`, with known input/session ids. Observation never answers questions, accepts tasks, resends or cancels work; normal supervision/`task_review` applies. Older nodes may time out rather than return an unrelated reply.

```json
{
  "type": "object",
  "required": [
    "cwd",
    "prompt"
  ],
  "properties": {
    "distinct_from": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["todo_id", "reason"],
        "additionalProperties": false,
        "properties": {
          "todo_id": {"type": "string"},
          "reason": {"type": "string"}
        }
      }
    },
    "wait_seconds": {
      "type": "integer",
      "minimum": 0,
      "description": "0/omitted: normal receipt"
    },
    "pool": {
      "type": "string",
      "description": "pool id or alias; it picks the computer, and a named machine must be in it"
    },
    "machine": {
      "type": "string",
      "description": "required unless pool is given"
    },
    "cwd": {
      "type": "string",
      "description": "absolute path or ~/…; with worktree, a directory of the repository to branch from"
    },
    "prompt": {
      "type": "string"
    },
    "skip_project_memory": {
      "type": "boolean",
      "description": "default false; true skips project/direction memory in prompt"
    },
    "attachments": {
      "type": "array",
      "maxItems": 8,
      "items": { "type": "string" },
      "description": "abs paths of chat files/images; copied and appended with mentions updated; others refused"
    },
    "launcher": {
      "type": "string",
      "description": "listed launcher (Claude Code, agy, pi, cursor); unknown refused with choices; omit for Coding default, answer says which"
    },
    "secret_env": {
      "type": "object",
      "maxProperties": 8,
      "additionalProperties": { "type": "string" },
      "description": "NAME → secret-provider reference (op://vault/item/field), never a value; card approval first"
    },
    "ultracode": {
      "type": "boolean",
      "description": "multi-agent workflows; default false"
    },
    "agy_mode": {
      "type": "string",
      "enum": ["boost", "goal", "teamwork"],
      "description": "agy only; empty: none"
    },
    "worktree": {
      "type": "object",
      "description": "engine-made worktree of cwd's repository",
      "required": [
        "branch"
      ],
      "properties": {
        "branch": {
          "type": "string",
          "description": "the branch to check out (made from the workspace's HEAD when it does not exist)"
        }
      }
    },
    "tier": {
      "type": "string",
      "description": "Preset shortcut (old names work); explicit launcher/model/effort/speed override it."
    },
    "host": {
      "type": "string",
      "description": "agy (Antigravity companion) or an enabled engine"
    },
    "speed": {
      "type": "string",
      "enum": ["standard", "fast", "ultrafast"],
      "description": "new-start speed; explicit choice overrides the tier. standard/omitted: launcher default. Codex: fast, ultrafast; Claude Code: fast only"
    },
    "effort": {
      "type": "string",
      "description": "Explicit effort; omit for tier/purpose default."
    },
    "model_aliases": {"type":"object","description":"New Claude Code terminal session only: sonnet_model, haiku_model, opus_model, fable_model, subagent_model → concrete IDs; omitted inherit.","additionalProperties":{"type":"string"}},
    "model": {
      "type": "string",
      "description": "Explicit model id or alias the agent takes; omit for the tier or purpose default."
    }
  }
}
```
