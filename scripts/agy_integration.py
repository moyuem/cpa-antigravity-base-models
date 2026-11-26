"""Exercise both unmodified agy and normalizer C libraries with an offline CLI.

This verifies the plugin boundary; it is not a substitute for a real CPA server
and account test. Upstream is pinned by the workflow for reproducible behavior.
"""
import base64
import ctypes as c
import json
import os
from pathlib import Path
import sys
import tempfile

class Buffer(c.Structure):
    _fields_ = [("ptr", c.c_void_p), ("len", c.c_size_t)]

Call = c.CFUNCTYPE(c.c_int, c.c_char_p, c.c_void_p, c.c_size_t, c.POINTER(Buffer))
Free = c.CFUNCTYPE(None, c.c_void_p, c.c_size_t)
Shutdown = c.CFUNCTYPE(None)

class API(c.Structure):
    _fields_ = [("abi_version", c.c_uint32), ("call", Call),
                ("free_buffer", Free), ("shutdown", Shutdown)]

class Plugin:
    def __init__(self, path):
        self.lib = c.CDLL(str(Path(path).resolve()))
        self.lib.cliproxy_plugin_init.argtypes = [c.c_void_p, c.POINTER(API)]
        self.lib.cliproxy_plugin_init.restype = c.c_int
        self.api = API()
        assert self.lib.cliproxy_plugin_init(None, c.byref(self.api)) == 0

    def call(self, method, body):
        request = json.dumps(body).encode()
        response = Buffer()
        code = self.api.call(method.encode(), request, len(request), c.byref(response))
        try:
            data = json.loads(c.string_at(response.ptr, response.len))
        finally:
            self.api.free_buffer(response.ptr, response.len)
        assert code == 0 and data["ok"], data
        return data.get("result")

def encoded(value):
    return base64.b64encode(json.dumps(value).encode()).decode()

with tempfile.TemporaryDirectory() as tmp:
    os.environ.update(HOME=tmp, USERPROFILE=tmp, XDG_CONFIG_HOME=tmp, APPDATA=tmp)
    mock = Path(tmp) / "agy"
    mock.write_text('''#!/usr/bin/env python3
import json, sys
args = sys.argv[1:]
if args == ["models"]:
    for base, levels in {"gemini-4-neon": ["low", "medium", "high", "xhigh"], "gpt-oss-120b": ["medium"], "claude-sonnet-5-5": ["low", "medium", "high"], "gemini-pro-orchestrator": []}.items():
        print(base + "\\t" + base)
        for level in levels:
            print(base + "-" + level + "\\t" + base + "-" + level)
    sys.exit(0)
def flag(name):
    return args[args.index(name)+1] if name in args else ""
sys.stdin.read()
print(json.dumps({"status": "SUCCESS", "response": json.dumps({"model": flag("--model"), "effort": flag("--effort")})}))
''')
    mock.chmod(0o700)
    normalizer = Plugin(sys.argv[1])
    upstream = Plugin(sys.argv[2])
    config = f'binary_path: "{mock}"\nworkdir: "{tmp}"\nlimits_tracking: false\n'
    upstream.call("plugin.register", {"config_yaml": base64.b64encode(config.encode()).decode(), "schema_version": 10})
    normalizer.call("plugin.register", {"schema_version": 10})
    models = upstream.call("model.for_auth", {"Metadata": {"home": tmp}})["Models"]
    body = {"data": [{"id": m["ID"], "owned_by": m["OwnedBy"]} for m in models]}
    filtered = normalizer.call("response.intercept_after", {"Kind": "model_list", "Body": encoded(body)})
    ids = [m["id"] for m in json.loads(base64.b64decode(filtered["Body"]))["data"]]
    assert set(ids) == {"default", "gemini-3.8-flash", "gemini-4-neon", "gpt-oss-120b", "claude-sonnet-5-5", "gemini-pro-orchestrator"}, ids
    assert len(ids) == len(set(ids))
    cases = [
        ("gemini-4-neon", "low", "gemini-4-neon", "low"),
        ("gemini-4-neon(xhigh)", "", "gemini-4-neon", "xhigh"),
        ("gemini-4-neon-medium", "", "gemini-4-neon", "medium"),
        ("gpt-oss-120b", "medium", "gpt-oss-120b", "medium"),
        ("gemini-pro-orchestrator", "", "gemini-pro-orchestrator", ""),
        ("claude-sonnet-5-5", "", "claude-sonnet-5-5", ""),
    ]
    for name, effort, want_model, want_effort in cases:
        route = normalizer.call("model.route", {"RequestedModel": name, "AvailableProviders": ["agy"]})
        assert route["Handled"] and route["TargetKind"] == "provider" and route["Target"] == "agy", route
        request = {"model": route["TargetModel"], "reasoning_effort": effort, "messages": [{"role": "user", "content": "test"}]}
        response = upstream.call("executor.execute", {"Model": route["TargetModel"], "AuthMetadata": {"home": tmp}, "Payload": encoded(request)})
        result = json.loads(base64.b64decode(response["Payload"]))
        actual = json.loads(result["choices"][0]["message"]["content"])
        assert actual == {"model": want_model, "effort": want_effort}, (name, actual)
        print(f"{name}: native model and effort verified")
    upstream.api.shutdown()
    normalizer.api.shutdown()
print("Two-plugin offline integration passed (Claude effort switching is unsupported by pinned upstream)")
