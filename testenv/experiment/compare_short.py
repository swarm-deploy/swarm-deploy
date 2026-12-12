"""Run the current assistant on the short-name suite."""
import argparse
import json
from pathlib import Path
import lab
import run

parser = argparse.ArgumentParser()
parser.add_argument('--candidate', choices=['C'], default='C')
parser.add_argument('--ids', default='all')
args = parser.parse_args()
variants = [args.candidate]
scenarios = json.loads((Path(__file__).parent / 'scenarios-short.json').read_text())
manifest = []
for index, scenario in enumerate(scenarios):
    if args.ids != 'all' and scenario['id'] not in args.ids.split(','):
        continue
    order = variants[index % len(variants):] + variants[:index % len(variants)]
    for variant in order:
        lab.switch(variant)
        lab.fixture('reset-replicas')
        result = run.run(scenario, variant, 'final')
        manifest.append(dict(group='short_comparison', run_id=result['run_id'], variant=variant,
                             scenario=scenario['id']))
        destination = lab.LAB / 'results' / ('short-comparison-' + args.candidate + '.json')
        destination.write_text(json.dumps(manifest, indent=2)+'\n')
lab.switch(args.candidate)
