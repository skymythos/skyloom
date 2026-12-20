"""CronJob producer: Kubernetes owns the clock; this process only emits an event."""
import hashlib
import hmac
import json
import os
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path


def cluster_internal(endpoint):
    """Plain HTTP is admissible only for a cluster-internal Service name, where
    the hostname itself proves the request never leaves the cluster network."""
    host = urllib.parse.urlsplit(endpoint).hostname or ''
    return host.endswith('.svc') or host.endswith('.svc.cluster.local')


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def main():
    token = Path('/var/run/secrets/kubernetes.io/serviceaccount/token').read_text()
    ca = '/var/run/secrets/kubernetes.io/serviceaccount/ca.crt'
    opener = urllib.request.build_opener(NoRedirect(), urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=ca)))
    namespace, job = os.environ['POD_NAMESPACE'], os.environ['JOB_NAME']
    request = urllib.request.Request(f'https://kubernetes.default.svc/apis/batch/v1/namespaces/{namespace}/jobs/{job}', headers={'Authorization': 'Bearer ' + token})
    with opener.open(request, timeout=10) as response:
        resource = json.load(response)
    # A Job created by the CronJob controller carries the occurrence timestamp as an
    # annotation. `kubectl create job --from=cronjob` does not, so fall back to the
    # Job's own creationTimestamp: a manual run is its own occurrence anyway.
    metadata = resource['metadata']
    scheduled = (metadata.get('annotations') or {}).get('batch.kubernetes.io/cronjob-scheduled-timestamp') or metadata['creationTimestamp']
    # Duplicate Jobs for a single occurrence have the same event ID; Job UID is not the key.
    event = {'id': os.environ['SCHEDULE_GENERATION'] + ':' + scheduled, 'occurredAt': scheduled,
             'subject': os.environ['SCHEDULE_ID'], 'data': json.loads(os.environ.get('EVENT_DATA', '{}'))}
    event['data']['scheduledAt'] = scheduled
    payload = json.dumps(event, sort_keys=True, separators=(',', ':')).encode()
    endpoint = os.environ['EVENT_URL']
    if not endpoint.startswith('https://') and not (endpoint.startswith('http://') and cluster_internal(endpoint)):
        raise ValueError('EVENT_URL must use HTTPS outside the cluster network')
    context = ssl.create_default_context(cafile=os.environ.get('EVENT_CA_FILE') or None)
    client = urllib.request.build_opener(NoRedirect(), urllib.request.HTTPSHandler(context=context))
    for attempt in range(4):
        timestamp = str(int(time.time()))
        signature = hmac.new(os.environ['EVENT_SECRET'].encode(), timestamp.encode() + b'.' + payload, hashlib.sha256).hexdigest()
        req = urllib.request.Request(endpoint, data=payload, headers={'Content-Type': 'application/json', 'X-Cowork-Timestamp': timestamp, 'X-Cowork-Signature': signature})
        try:
            with client.open(req, timeout=15) as response:
                if response.status != 202:
                    raise ValueError('Unexpected ingress acknowledgement')
                print('Event durably accepted:', event['id'])
                return
        except urllib.error.HTTPError as error:
            if error.code < 500 and error.code != 429:
                raise RuntimeError(f'Ingress rejected event: HTTP {error.code}') from None
        except (urllib.error.URLError, TimeoutError):
            pass
        time.sleep(2 ** attempt)
    raise RuntimeError('Event dispatch retry budget exhausted')


if __name__ == '__main__':
    main()
