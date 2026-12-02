def rivet_main(argv=None):
    import argparse
    import json
    import os
    from pathlib import Path
    from tempfile import TemporaryDirectory

    parser = argparse.ArgumentParser()
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--stub", choices=("valid", "invalid"))
    args = parser.parse_args(argv)
    if args.dry_run != bool(args.stub):
        parser.error("use --dry-run together with --stub valid or --stub invalid")

    def findings(paths):
        result = check(paths)
        if not isinstance(result, list) or any(not isinstance(v, str) or not v.strip() for v in result):
            raise ValueError("check must return a list of diagnostic strings")
        return result

    if args.dry_run:
        valid = args.stub == "valid"
        cwd = Path.cwd()
        with TemporaryDirectory() as tmp:
            os.chdir(tmp)
            try:
                paths = {}
                for i, (key, filename) in enumerate(RIVET_OUTPUTS.items()):
                    parent = Path(tmp) / str(i)
                    parent.mkdir()
                    paths[key] = parent / Path(filename).name
                expected = make_fixture(paths, valid)
                result = findings(paths)
                if valid and result:
                    raise ValueError(f"valid stub rejected: {result}")
                if not valid and (not isinstance(expected, str) or not expected.strip()
                                  or not any(expected in msg for msg in result)):
                    raise ValueError(f"invalid stub expected {expected!r}, observed {result!r}")
            finally:
                os.chdir(cwd)
        print(json.dumps({"stub": args.stub, "findings": result}))
        return 0
    result = findings({k: Path(v) for k, v in RIVET_OUTPUTS.items()})
    for msg in result:
        print(msg)
    return int(bool(result))


if __name__ == "__main__":
    import sys
    import traceback
    try:
        verdict = rivet_main()
    except Exception:
        traceback.print_exc()
        verdict = 70
    sys.exit(verdict)
