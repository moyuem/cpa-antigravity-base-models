"""Load the actual shared library and verify its C ABI and RPC behavior."""
import ctypes as c
import json
from pathlib import Path
import sys

class Buffer(c.Structure):
    _fields_ = [("ptr", c.c_void_p), ("len", c.c_size_t)]

Call = c.CFUNCTYPE(c.c_int, c.c_char_p, c.c_void_p, c.c_size_t, c.POINTER(Buffer))
Free = c.CFUNCTYPE(None, c.c_void_p, c.c_size_t)
Shutdown = c.CFUNCTYPE(None)

class API(c.Structure):
    _fields_ = [("abi_version", c.c_uint32), ("call", Call),
                ("free_buffer", Free), ("shutdown", Shutdown)]

library = c.CDLL(str(Path(sys.argv[1]).resolve()))
library.cliproxy_plugin_init.argtypes = [c.c_void_p, c.POINTER(API)]
library.cliproxy_plugin_init.restype = c.c_int
api = API()
assert library.cliproxy_plugin_init(None, c.byref(api)) == 0
assert api.abi_version == 1

def rpc(method, payload, success=True):
    request = json.dumps(payload).encode()
    response = Buffer()
    code = api.call(method.encode(), request, len(request), c.byref(response))
    try:
        data = json.loads(c.string_at(response.ptr, response.len))
    finally:
        api.free_buffer(response.ptr, response.len)
    assert (code == 0) == success
    assert data["ok"] == success
    return data.get("result", data.get("error"))

registration = rpc("plugin.register", {"schema_version": 10})
assert registration["metadata"]["Version"] == "0.2.0"
assert registration["capabilities"]["model_router"]
route = rpc("model.route", {"RequestedModel": "gemini-4-carbon(low)",
                            "AvailableProviders": ["antigravity"]})
assert route["TargetModel"] == "gemini-4-carbon-high(low)"
route = rpc("model.route", {"RequestedModel": "gemini-4-neon(xhigh)",
                            "AvailableProviders": ["agy"]})
assert route["Target"] == "agy"
assert route["TargetModel"] == "agy/gemini-4-neon(xhigh)"
assert not rpc("model.route", {"RequestedModel": "gemini-4-carbon",
                               "AvailableProviders": []})["Handled"]
assert rpc("unknown", {}, False)["code"] == "unknown_method"
api.shutdown()
print("Native library smoke test passed")
