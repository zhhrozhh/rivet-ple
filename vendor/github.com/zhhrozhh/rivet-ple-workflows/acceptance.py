"""Attach reviewed script paths and content digests to the compiled graph."""
import ast
import hashlib
import subprocess
import sys


def prepare(report):
    data = (directory / 'final_task_plan.json').read_bytes()
    if hashlib.sha256(data).hexdigest() != expected_graph_hash:
        raise ValueError('finalized task graph changed during acceptance planning')
    graph = json.loads(data)
    tasks = {t['id']: t for t in graph['tasks']}
    selected = globals().get("selected_task")
    if selected is not None:
        tasks = {selected: tasks[selected]}
    rows = report['tasks']
    if len(rows) != len(tasks) or {r['id'] for r in rows} != set(tasks):
        raise ValueError('cover every finalized task exactly once')
    for row in rows:
        task = tasks[row['id']]
        root = directory / 'acceptance' / task['id']
        checks = row['checks']
        expected = {str(i) for i in range(len(task['checks']))}
        if len(checks) != len(expected) or {c['index'] for c in checks} != expected:
            raise ValueError(f"{task['id']}: cover each original check exactly once")
        scripts = {}
        for check in checks:
            rule = task['checks'][int(check['index'])].get('rule', {})
            if rule.get('basis_kind') == 'unresolved' and check['scripts']:
                raise ValueError(f"{task['id']} check {check['index']}: unresolved interpretation requires manual review")
            if not check['scripts'] and (rule.get('predicates') or rule.get('operation') not in (None, '', 'manual', 'other')) and rule.get('basis_kind') != 'unresolved':
                raise ValueError(f"{task['id']} check {check['index']}: attach a calibrated checker for the computable rule")
            attached = []
            for name in check['scripts']:
                p = Path(name)
                if p.parent != root or p.resolve() != p or p.suffix != '.py' or not p.is_file():
                    raise ValueError(f'invalid acceptance script: {name}')
                data = p.read_bytes()
                try:
                    tree = ast.parse(data, name)
                    compile(tree, name, 'exec')
                    functions = {n.name for n in tree.body if isinstance(n, ast.FunctionDef)}
                    if not {'check', 'make_fixture'} <= functions:
                        raise ValueError(f'{name}: define check(outputs) and make_fixture(outputs, valid)')
                except SyntaxError as exc:
                    raise ValueError(f'{name}: {exc}') from exc
                outputs = {out['id']: out['path'] for out in task['outputs']}
                source = data + b'\nRIVET_OUTPUTS = ' + repr(outputs).encode() + b'\n' + checker_cli.encode()
                digest = hashlib.sha256(source).hexdigest()
                target = root / (digest + '.py')
                if target.is_symlink():
                    raise ValueError(f'invalid checker destination: {target}')
                target.write_bytes(source)
                if str(target) not in scripts:
                    try:
                        trial = subprocess.run([sys.executable, '-c', checker_runner, str(target), digest,
                                                str(target), 'calibrate'], capture_output=True, text=True, timeout=60)
                    except subprocess.TimeoutExpired as exc:
                        raise ValueError(f'{name}: checker calibration timed out') from exc
                    if trial.returncode:
                        raise ValueError(f"{name}: calibration failed: {trial.stderr[-3200:]} {trial.stdout[-800:]}")
                attached.append(str(target))
                scripts[str(target)] = digest
            check['scripts'] = attached
        task['checker_protocol'] = 'stub-v1'
        task['acceptance_checks'] = sorted(checks, key=lambda c: int(c['index']))
        task['auto_verification_scripts'] = [dict(path=p, sha256=h) for p, h in scripts.items()]
    return tasks[selected] if selected is not None else graph
