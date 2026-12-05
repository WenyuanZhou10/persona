"""The mixed-manager Integrations rollout, with wire examples shared with server and Web tests."""
from collections import Counter
import json
import os
from pathlib import Path
from urllib.parse import unquote

BASE = "/api/v1/assistant/integrations"
FIXTURES = Path(__file__).resolve().parents[2] / "spec/fixtures/integrations-projection"
# Manager id: display name, projection support, effective Labs setting
MATRIX = {
    "assistant": ("Graduated", True, True),
    "m-3fa21c": ("Projection, Labs off", True, False),
    "m-9b1001": ("Legacy, Labs on", False, True),
    "m-9b1002": ("Legacy, Labs off", False, False),
}


def with_owner(value, manager):
    if isinstance(value, list):
        return [with_owner(item, manager) for item in value]
    if isinstance(value, dict):
        return {key: dict(item, manager=manager) if key == "ref" else with_owner(item, manager)
                for key, item in value.items()}
    return value


def register(d):
    d.help("MOCK_INTEGRATIONS_MATRIX=1  four online managers spanning projection support and the Integrations Labs setting")
    hub = d.hub
    if os.environ.get("MOCK_INTEGRATIONS_MATRIX") != "1" or not hub._stamps():
        return
    cases = [case["expected"] for filename in ("builtin-details.json", "views.json")
             for case in json.loads((FIXTURES / filename).read_text(encoding="utf-8"))["cases"]]
    details = {}
    for case in cases:
        if "detail" in case and case["detail"]["item"]["ref"]["id"] != "bridge":
            detail = case["detail"]
            ref = detail["item"]["ref"]
            details[ref["kind"], ref["id"]] = detail
    # WeChat uses the existing channel settings fixture, whose routing values follow each manager's Labs setting.
    if hub.CHANNELS_MODE:
        ref = {"kind": "channel", "id": "wechat"}
        available = {"state": "available"}
        details["channel", "wechat"] = {
            "item": {"ref": ref, "name": "WeChat", "origin": "standalone_channel",
                     "availability": available, "capabilities": ["channels"]},
            "sections": [{"kind": "conversation_and_push", "ref": ref, "availability": available, "edit": "settings"}],
            "availability": [],
        }
    aliases = {("connector", id): (kind, id) for kind, id in (("extension", "imessage"), ("service", "lark"), ("service", "mail"))}

    def detail_for(key, manager):
        detail = with_owner(details[key], manager)
        if key == ("channel", "wechat"):
            detail["item"]["name"] = "WeChat" if manager == "assistant" else "Work WeChat"
        return detail

    def seed():
        entries = {entry["id"]: entry for entry in hub.MANAGERS["list"]}
        for manager, (name, projection, labs) in MATRIX.items():
            if manager not in entries:
                entries[manager] = {"id": manager, "name": name, "online": True}
                hub.MANAGERS["list"].append(entries[manager])
            if projection:
                entries[manager]["integrations_projection_v1"] = True
            hub.MANAGER_INTEGRATIONS_V2[manager] = labs

    def read(h, req):
        selection = hub.other_manager(h)
        if selection and selection[1]:
            return h.send_json(*selection[1])
        manager = selection[0] if selection else hub.MANAGERS["default"]
        entry = next(entry for entry in hub.MANAGERS["list"] if entry["id"] == manager)
        if not entry.get("integrations_projection_v1"):
            return h.send_json({"error": "Not Found"}, 404, add_error_code=False)
        if hub.is_read_only(h):
            return h.send_json({"error": "Forbidden"}, 403)
        if req.path == BASE:
            items = [detail_for(key, manager)["item"] for key in details]
            counts = Counter(cap for item in items for cap in item["capabilities"])
            return h.send_json({"items": items, "availability": [],
                                "counts": {"all": len(items), **{key: counts[key] for key in ("channels", "data", "tools")}}})
        key = tuple(map(unquote, req.match.groups()))
        canonical = aliases.get(key, key)
        if canonical not in details:
            return h.send_json({"error": "Not Found"}, 404, add_error_code=False)
        return h.send_json(detail_for(canonical, manager))

    def graduated(h, req):
        manager = h.headers.get("X-Persona-Manager") or req.query.get("manager", [""])[0]
        if manager != "assistant" or hub.is_read_only(h):
            return False
        try:
            body = req.json()
        except ValueError:
            return False
        if not isinstance(body, dict) or body.get("integrations_v2") is not False:
            return False
        return h.send_json({"error": "Integrations is enabled for this assistant.", "code": "integrations_v2_graduated"}, 409)

    seed()
    d.on_reset(seed)
    d.route("GET", BASE, read)
    d.route("GET", BASE + r"/([^/]+)/([^/]+)", read)
    d.route("PUT", "/api/v1/assistant", graduated)
