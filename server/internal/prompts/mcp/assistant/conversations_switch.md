Preview switches. `fresh_segment` needs idle (else `busy`); busy chats wait. Returns batch/restore IDs. Handoff switches run asynchronously: `switching`/`queued` (`settled: false`) is not done—poll `batch_id` until `outcome: "switched"` (`settled: true`, `phase: "accepted"`); report `refused` (`phase: "rejected"`) with `reason`.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "conversation_ids": {
      "type": "array",
      "items": {"type": "string"},
      "minItems": 1,
      "maxItems": 50,
      "uniqueItems": true
    },
    "machine_id": {"type": "string"},
    "target_machine_id": {"type": "string"},
    "runtime": {"type": "string"},
    "channel": {"type": "string"},
    "launcher": {"type": "string"},
    "model": {"type": "string"},
    "effort": {"type": "string"},
    "permission_mode": {"type": "string"},
    "fresh_segment": {"type": "boolean"},
    "preview": {"type": "boolean"},
    "restore_batch_id": {"type": "string"},
    "batch_id": {"type": "string"}
  }
}
```
