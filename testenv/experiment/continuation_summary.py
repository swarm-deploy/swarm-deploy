"""Join explicit factual continuation assessments with all measured attempts."""
import collections
import json
import statistics
from pathlib import Path
import analyze
import budget

ROOT = Path(__file__).parent
FIELDS = (
    'usd', 'unresolved_usd', 'input_tokens', 'output_tokens', 'cached_input_tokens',
    'llm_calls', 'tool_load_calls', 'router_calls', 'router_usd', 'schema_json_chars',
    'structured_output_schema_chars', 'system_base_chars', 'catalog_chars',
    'history_and_user_chars', 'rag_chars', 'tool_call_json_chars', 'tool_result_chars',
)


def summarize(rows, measured):
    selected = [measured[row['run_id']] for row in rows]
    outcomes = collections.Counter(row['outcome'] for row in rows)
    totals = {key: sum(m.get(key, 0) for m in selected) for key in FIELDS}
    return dict(n=len(rows), outcomes=dict(outcomes),
                success_rate=outcomes['pass'] / len(rows),
                committed_usd_per_success=totals['usd'] / outcomes['pass'] if outcomes['pass'] else None,
                mean_committed_usd=totals['usd'] / len(rows),
                mean_seconds=statistics.mean(m['duration_seconds'] for m in selected),
                median_seconds=statistics.median(m['duration_seconds'] for m in selected),
                max_seconds=max(m['duration_seconds'] for m in selected),
                trace_dialogs=sum(bool(m['trace_ids']) for m in selected),
                executed_tools=sum(len(m['executed_tools'] or []) for m in selected), **totals)


def main():
    assessments = json.loads((ROOT / 'CONTINUATION_ASSESSMENTS.json').read_text())
    original = json.loads((ROOT / 'ASSESSMENTS.json').read_text())
    measured = {}
    for path in budget.RESULTS.glob('[ABC]*-*.json'):
        d = json.loads(path.read_text())
        if 'scenario' in d and 'calls' in d:
            measured[d['run_id']] = analyze.measure(d)
    result = {'original_primary': {}, 'continuation': {}}
    for variant in ('A', 'B', 'C'):
        result['original_primary'][variant] = summarize(
            [row for row in original['primary'] if row['variant'] == variant], measured)
    for group in sorted({r['group'] for r in assessments['rows']}):
        result['continuation'][group] = {}
        for variant in sorted({r['variant'] for r in assessments['rows'] if r['group'] == group}):
            rows = [r for r in assessments['rows'] if r['group'] == group and r['variant'] == variant]
            result['continuation'][group][variant] = summarize(rows, measured)
    stages = budget.summary()
    result['budget'] = dict(attempts=sum(r['attempts'] for r in stages),
                            known_usd=sum(r['usage_usd'] for r in stages),
                            unresolved_usd=sum(r['unresolved_usd'] for r in stages),
                            committed_usd=sum(r['committed_usd'] for r in stages), stages=stages)
    (budget.RESULTS / 'continuation-summary.json').write_text(json.dumps(result, ensure_ascii=False, indent=2)+'\n')
    print(json.dumps({k: v for k, v in result['budget'].items() if k != 'stages'}, indent=2))


if __name__ == '__main__':
    main()
