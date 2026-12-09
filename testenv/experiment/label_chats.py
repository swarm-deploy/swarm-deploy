"""Label only chats created by recorded experiment runs, without any LLM call."""
import json
from pathlib import Path
import urllib.request
import run

renamed = []
for path in sorted((Path(__file__).parent / 'results').glob('[ABC]*-*.json')):
    data = json.loads(path.read_text())
    if not data.get('turns') or 'scenario' not in data:
        continue
    conversation = data['turns'][0]['response'].get('conversation_id')
    if not conversation:
        continue  # A pre-chat security rejection has no persisted conversation.
    title = '[' + data['variant'] + '] ' + data['scenario']['id'] + ' ' + data['run_id'].split('-')[-1]
    request = urllib.request.Request(run.API + '/api/v1/assistant/chats/' + conversation + '/title',
                                     data=json.dumps({'title': title[:60]}).encode(), method='PUT',
                                     headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(request, timeout=30) as response:
        json.load(response)
    renamed.append({'conversation_id': conversation, 'run_id': data['run_id'], 'title': title[:60]})
(Path(__file__).parent / 'results/chat-labels.json').write_text(json.dumps(renamed, ensure_ascii=False, indent=2))
print('Labelled', len(renamed), 'experiment chats')
