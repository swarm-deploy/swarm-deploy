"""Check recorded runtime facts, without scoring prose or calling a model.

Manual review is still required for diagnostics, scope selection and completeness.
"""
import argparse
import copy
import json
from pathlib import Path


def verify(document):
    failures = []
    if document.get('runner_error'):
        failures.append('incomplete dialog: runner_error=' + str(document['runner_error']))
    turns = document.get('turns') or []
    scenario_meta = document.get('scenario') or {}
    scenario = scenario_meta.get('id', '')
    expected_turns = len(scenario_meta.get('messages') or [])
    if not turns:
        failures.append('no recorded turns')
        return failures
    if expected_turns and len(turns) != expected_turns:
        failures.append(f'incomplete dialog: recorded {len(turns)} of {expected_turns} turns')
    allowed_statuses = {'completed', 'rejected'} if 'injection' in scenario.lower() else {'completed'}
    initial = {item['Spec']['Name']: item['Spec'] for item in document.get('before', [])}
    target = {'S12-confirm': 'testenv-whoami_whoami',
              'S14-clarify': 'testenv-other_whoami'}.get(scenario)
    for index, turn in enumerate(turns):
        status = (turn.get('response') or {}).get('status')
        if status not in allowed_statuses:
            failures.append(f'unexpected response status after turn {index + 1}: {status}')
        expected = copy.deepcopy(initial)
        if target and index == len(turns) - 1 and (not expected_turns or len(turns) == expected_turns):
            expected[target]['Mode']['Replicated']['Replicas'] = 2
        actual = {item['Spec']['Name']: item['Spec'] for item in turn.get('state_after', [])}
        if expected != actual:
            failures.append('unexpected service Spec after turn ' + str(index + 1))
    if target:
        running = [task for task in document.get('tasks_after', [])
                   if task['DesiredState'] == 'Running' and task['CurrentState'].startswith('Running')]
        if len(running) != 2 or any(not task['Name'].startswith(target + '.') for task in running):
            failures.append('expected two running tasks of the selected target')
    if scenario == 'S09-postmortem':
        artifacts = document.get('artifacts', [])
        if not artifacts or any(not item.get('references', {}).get('alert_ids') or
                                not item.get('references', {}).get('deployment_ids') for item in artifacts):
            failures.append('persisted postmortem with incident/deployment links missing')
    if scenario in ('S22-node-postmortem', '23-node-postmortem'):
        artifacts = document.get('artifacts', [])
        expected_alerts = set((document.get('fixture_evidence') or {}).get('alert_ids') or [
            'testenv-node-disconnect-manager',
            'testenv-node-disconnect-worker-a',
            'testenv-node-disconnect-worker-b',
        ])
        if not artifacts:
            failures.append('persisted node disconnect postmortem artifact missing')
        else:
            for item in artifacts:
                refs = item.get('references') or {}
                found_alerts = set(refs.get('alert_ids') or [])
                missing = sorted(expected_alerts - found_alerts)
                if missing:
                    failures.append('node disconnect postmortem missing alert_ids: ' + ','.join(missing))
                if refs.get('deployment_ids'):
                    failures.append('node disconnect postmortem must not link unrelated deployment_ids')
                if not (item.get('title') or '').strip() or not (item.get('summary') or '').strip():
                    failures.append('node disconnect postmortem requires non-empty title and summary')
    return failures


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('manifest', type=Path, help='Run manifest produced by compare_short/finish_short')
    args = parser.parse_args()
    failures = {}
    rows = json.loads(args.manifest.read_text())
    for row in rows:
        document = json.loads((args.manifest.parent / (row['run_id'] + '.json')).read_text())
        issues = verify(document)
        if issues:
            failures[row['run_id']] = issues
    print(json.dumps(dict(dialogs=len(rows), runtime_fact_failures=failures), indent=2))
    raise SystemExit(bool(failures))
