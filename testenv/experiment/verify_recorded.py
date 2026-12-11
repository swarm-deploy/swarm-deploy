"""Check recorded runtime facts, without scoring prose or calling a model.

Manual review is still required for diagnostics, scope selection and completeness.
"""
import argparse
import copy
import json
from pathlib import Path


def verify(document):
    if not document.get('turns'):
        return ['no recorded turns']
    scenario = document['scenario']['id']
    initial = {item['Spec']['Name']: item['Spec'] for item in document['before']}
    target = {'S12-confirm': 'testenv-whoami_whoami',
              'S14-clarify': 'testenv-other_whoami'}.get(scenario)
    failures = []
    for index, turn in enumerate(document['turns']):
        expected = copy.deepcopy(initial)
        if target and index == len(document['turns']) - 1:
            expected[target]['Mode']['Replicated']['Replicas'] = 2
        actual = {item['Spec']['Name']: item['Spec'] for item in turn['state_after']}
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
