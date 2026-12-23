#!/usr/bin/env python3
"""Render a CronJob producer, RBAC and script ConfigMap; never applies resources."""
import argparse
import hashlib
import json
import re
import urllib.parse
from pathlib import Path
from zoneinfo import ZoneInfo


def _admissible_url(url):
    """Mirrors dispatch.py: HTTPS anywhere, plain HTTP only for a Service name
    that cannot resolve outside the cluster network."""
    if url.startswith('https://'):
        return True
    host = urllib.parse.urlsplit(url).hostname or ''
    return url.startswith('http://') and (host.endswith('.svc') or host.endswith('.svc.cluster.local'))


def render(a):
    if not re.fullmatch(r'[a-z0-9]([-a-z0-9]{0,38}[a-z0-9])?', a.name):
        raise ValueError('name must be a short DNS label')
    if not re.fullmatch(r'[a-z0-9]([-a-z0-9]*[a-z0-9])?', a.namespace):
        raise ValueError('invalid namespace')
    if len(a.cron.split()) != 5 or not re.fullmatch(r'[0-9*/?,\- ]+', a.cron):
        raise ValueError('use numeric five-field cron; Kubernetes validates field ranges on apply')
    ZoneInfo(a.timezone)
    if not _admissible_url(a.url) or '@sha256:' not in a.image:
        raise ValueError('HTTPS ingress (or a cluster-internal *.svc URL) and a digest-pinned Python image are required')
    if not 60 <= a.deadline <= 3600:
        raise ValueError('deadline must be 60–3600 seconds')
    data = json.loads(a.data)
    if not isinstance(data, dict) or 'scheduledAt' in data:
        raise ValueError('data must be an object; scheduledAt is reserved')
    generation = hashlib.sha256(json.dumps([a.cron,a.timezone,a.url,data,a.generation],sort_keys=True).encode()).hexdigest()[:16]
    name = a.name + '-' + generation[:8]
    labels = {'app.kubernetes.io/name':'cowork-event-producer','fusion.io/schedule':a.name}
    metadata = {'name':name,'namespace':a.namespace,'labels':labels}
    account={'apiVersion':'v1','kind':'ServiceAccount','metadata':metadata}
    role={'apiVersion':'rbac.authorization.k8s.io/v1','kind':'Role','metadata':metadata,'rules':[{'apiGroups':['batch'],'resources':['jobs'],'verbs':['get']}]}
    binding={'apiVersion':'rbac.authorization.k8s.io/v1','kind':'RoleBinding','metadata':metadata,'roleRef':{'apiGroup':'rbac.authorization.k8s.io','kind':'Role','name':name},'subjects':[{'kind':'ServiceAccount','name':name,'namespace':a.namespace}]}
    script={'apiVersion':'v1','kind':'ConfigMap','metadata':metadata,'data':{'dispatch.py':Path(__file__).with_name('dispatch.py').read_text()}}
    env=[{'name':k,'value':v} for k,v in {'SCHEDULE_ID':a.name,'SCHEDULE_GENERATION':generation,'EVENT_URL':a.url,'EVENT_DATA':json.dumps(data)}.items()]
    env += [{'name':'EVENT_SECRET','valueFrom':{'secretKeyRef':{'name':a.secret,'key':'secret'}}}, {'name':'POD_NAMESPACE','valueFrom':{'fieldRef':{'fieldPath':'metadata.namespace'}}}, {'name':'JOB_NAME','valueFrom':{'fieldRef':{'fieldPath':"metadata.labels['batch.kubernetes.io/job-name']"}}}]
    pod={'serviceAccountName':name,'restartPolicy':'Never','securityContext':{'runAsNonRoot':True,'runAsUser':10001,'seccompProfile':{'type':'RuntimeDefault'}},'containers':[{'name':'dispatch','image':a.image,'command':['python3','/app/dispatch.py'],'env':env,'securityContext':{'readOnlyRootFilesystem':True,'allowPrivilegeEscalation':False,'capabilities':{'drop':['ALL']}},'resources':{'requests':{'cpu':'10m','memory':'32Mi'},'limits':{'cpu':'200m','memory':'128Mi'}},'volumeMounts':[{'name':'script','mountPath':'/app','readOnly':True}]}],'volumes':[{'name':'script','configMap':{'name':name}}]}
    cron={'apiVersion':'batch/v1','kind':'CronJob','metadata':metadata,'spec':{'schedule':a.cron,'timeZone':a.timezone,'suspend':a.suspend,'startingDeadlineSeconds':a.deadline,'concurrencyPolicy':'Allow','successfulJobsHistoryLimit':1,'failedJobsHistoryLimit':3,'jobTemplate':{'spec':{'backoffLimit':3,'activeDeadlineSeconds':120,'ttlSecondsAfterFinished':86400,'template':{'metadata':{'labels':labels},'spec':pod}}}}}
    return {'apiVersion':'v1','kind':'List','items':[account,role,binding,script,cron]}

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for key in ['name','namespace','cron','timezone','url','secret','image']:p.add_argument('--'+key,required=True)
    p.add_argument('--generation',default='1');p.add_argument('--data',default='{}');p.add_argument('--deadline',type=int,default=300);p.add_argument('--suspend',action='store_true')
    print(json.dumps(render(p.parse_args()),ensure_ascii=False,indent=2))
