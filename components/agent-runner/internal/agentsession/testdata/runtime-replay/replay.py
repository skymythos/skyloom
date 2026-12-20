"""Replay only the external ACP transport; all Fusion execution code runs normally."""
import json
import pathlib
import sys

fixture, root, done = sys.argv[1:]
transcript = json.loads(pathlib.Path(fixture).read_text())
assert transcript['protocol'] == 'acp-v1'
ids = {}


def expand(value):
    if isinstance(value, str):
        return value.replace('$ROOT', root)
    if isinstance(value, list):
        return [expand(item) for item in value]
    if isinstance(value, dict):
        return {key: expand(item) for key, item in value.items()}
    return value


for ordinal, entry in enumerate(transcript['entries']):
    expected = expand(entry['frame'])
    if entry['type'] == 'expect_outbound':
        line = sys.stdin.readline()
        assert line, f'premature EOF at frame {ordinal}'
        actual = json.loads(line)
        if 'id' in expected and 'method' in expected:
            # Only transport correlation IDs may change; policy, payload and paths stay exact.
            assert type(actual.get('id')) in (int, str), 'invalid request correlation ID'
            ids[str(expected['id'])] = actual['id']
            expected['id'] = actual.get('id')
        assert actual == expected, f'frame {ordinal}: expected {expected!r}, got {actual!r}'
    else:
        assert entry['type'] == 'emit_inbound', entry['type']
        if 'id' in expected and 'method' not in expected:
            expected['id'] = ids[str(expected['id'])]
        print(json.dumps(expected), flush=True)
pathlib.Path(done).write_text('complete')
# Remain alive until the real owner closes the process; reject unexpected extra work.
assert not sys.stdin.readline(), 'unexpected command after transcript completed'
