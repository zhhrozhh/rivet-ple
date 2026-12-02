"""Run the exact planned checker bytes and distinguish a crash from a verdict."""
import hashlib
import json
import time
import pathlib
import sys
import traceback
import types


def run():
    physical, digest, logical, mode = sys.argv[1:]
    source = pathlib.Path(physical).read_bytes()
    if hashlib.sha256(source).hexdigest() != digest:
        print("Acceptance script digest mismatch", file=sys.stderr)
        return 78
    sys.argv = [logical]
    sys.path[0] = str(pathlib.Path(logical).parent)
    module = types.ModuleType("__main__" if mode == "original" else "revised_check")
    module.__file__ = logical
    sys.modules[module.__name__] = module
    if mode == "original":
        try:
            exec(compile(source, logical, "exec"), module.__dict__)
        except SystemExit as exc:
            return exc.code
        return 0
    compiled = compile(source, logical, "exec")
    if mode == "calibrate":
        cases = []
        record = pathlib.Path(physical).with_suffix(".preflight.json")
        try:
            for stub in ("valid", "invalid"):
                started = time.monotonic()
                case = {"stub": stub, "passed": False}
                cases.append(case)
                try:
                    namespace = {"__file__": logical, "__name__": "rivet_preflight"}
                    exec(compiled, namespace)
                    if namespace["rivet_main"](["--dry-run", "--stub", stub]) != 0:
                        raise ValueError(f"{stub} stub failed")
                    case["passed"] = True
                except (Exception, SystemExit):
                    case["error"] = traceback.format_exc()
                    raise
                finally:
                    case["elapsed_seconds"] = round(time.monotonic() - started, 6)
        finally:
            import tempfile
            with tempfile.NamedTemporaryFile(mode="w", dir=record.parent, delete=False) as f:
                json.dump({"sha256": digest, "cases": cases}, f)
            pathlib.Path(f.name).replace(record)
        return 0
    exec(compiled, module.__dict__)
    return module.rivet_main([])


if __name__ == "__main__":
    try:
        code = run()
    except (Exception, SystemExit):
        traceback.print_exc()
        code = 70
    sys.exit(code)
