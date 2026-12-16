"""Frozen held-out paraphrases and explicit key-case repeats; no model judge."""
import argparse
import json
from pathlib import Path
import lab
import run

parser = argparse.ArgumentParser()
parser.add_argument('--variant', required=True)
parser.add_argument('--holdout-group', default='short_holdout')
args = parser.parse_args()
lab.switch(args.variant)
manifest = []

def execute(scenario, group):
    lab.fixture('reset-replicas')
    result = run.run(scenario, args.variant, 'final')
    manifest.append(dict(group=group, variant=args.variant, scenario=scenario['id'], run_id=result['run_id']))
    (lab.LAB / 'results' / ('finish-short-' + args.variant + '.json')).write_text(json.dumps(manifest, indent=2)+'\n')

for scenario in json.loads((Path(__file__).parent / 'holdout-short.json').read_text()):
    execute(scenario, args.holdout_group)
keys = {'S05-bad-image','S09-postmortem','S10-previous-config','S11-topic','S12-confirm','S14-clarify','S17-api-error'}
scenarios = [s for s in json.loads((Path(__file__).parent / 'scenarios-short.json').read_text()) if s['id'] in keys]
for repeat in range(2):
    for scenario in scenarios[repeat:] + scenarios[:repeat]:
        execute(scenario, 'short_repeats')
lab.fixture('reset-replicas')
