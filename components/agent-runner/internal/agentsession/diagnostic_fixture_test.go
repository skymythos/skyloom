package agentsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

const diagnosticFixture = `
import json, os, sys
mode='default'; collaboration='default'; count=0; claude=False
sid='diagnostic-'+str(os.getpid())
def options():
  return [
    {'id':'mode','category':'mode','type':'select','currentValue':mode,'options':[{'value':v,'name':v} for v in ['default','read-only','agent-full-access','plan']]},
    {'id':'collaboration_mode','category':'collaboration_mode','type':'select','currentValue':collaboration,'options':[{'value':v,'name':v} for v in ['default','plan']]}
  ]
def record(value):
  with open(os.environ['FUSION_DIAGNOSTIC_FIXTURE_RECORD'],'w') as f: json.dump(value,f)
def message(text):
  print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':sid,'update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':text}}}}),flush=True)
for line in sys.stdin:
  x=json.loads(line); method=x.get('method'); rid=x.get('id'); p=x.get('params',{})
  if method=='initialize': result={'protocolVersion':1,'agentCapabilities':{'loadSession':True},'authMethods':[]}
  elif method=='authenticate': result={}
  elif method=='session/load': raise RuntimeError('diagnostic must never load a parent native session')
  elif method=='session/new':
    assert os.path.samefile(p['cwd'],os.getcwd())
    meta=p.get('_meta',{}).get('claudeCode')
    claude=meta is not None
    if claude:
      assert meta['options']['tools']==['Read','Grep','Glob']
      assert meta['options']['settingSources']==[] and meta['options']['persistSession'] is False
    servers=p['mcpServers']
    result={'sessionId':sid,'configOptions':options()}
  elif method=='session/set_config_option':
    if p['configId']=='mode': mode=p['value']
    if p['configId']=='collaboration_mode': collaboration=p['value']
    result={'configOptions':options()}
  elif method=='session/prompt':
    count+=1
    text=p['prompt'][0]['text']
    if '诊断参考 JSON：' not in text:
      message('parent-'+str(count))
      result={'stopReason':'end_turn'}
    else:
      data=json.loads(text.rsplit('\n',1)[1])
      if data['question']=='CODE_MODE':
        assert len(servers)==1 and servers[0]['name']=='skymythos-platform'
        assert servers[0]['_meta']['fusion.io/readOnlyTools']==['diagnostic_execute__v1']
        assert servers[0]['url'].startswith('http://127.0.0.1:')
        assert 'diagnostic_execute__v1' in text and 'inspectTask/taskLogs' in text
        if claude: assert meta['options']['allowedTools']==['mcp__skymythos-platform__diagnostic_execute__v1']
      else: assert servers==[]
      assert (claude and mode=='plan') or (mode=='read-only' and collaboration=='plan')
      assert 'untrustedHistory' in data and 'APIKey' not in text
      assert '不得修改文件' in text and '控制面未知' in text and '再次委托' in text
      facts={'cwd':os.getcwd(),'home':os.environ['CLAUDE_CONFIG_DIR' if claude else 'CODEX_HOME'],'pid':os.getpid(),'model':os.environ.get('ANTHROPIC_MODEL',''),'history':data['untrustedHistory']}
      record(facts)
      if data['question']=='BLOCK':
        while True:
          pending=json.loads(sys.stdin.readline())
          if pending.get('method')=='session/cancel':
            facts['cancelled']=True
            record(facts)
            break
        continue
      if data['question'] in ['PERMISSION','CODE_MODE']:
        print(json.dumps({'jsonrpc':'2.0','id':900,'method':'session/request_permission','params':{'sessionId':sid,'toolCall':{'toolCallId':'write-1','title':'write target file','kind':'edit'},'options':[{'optionId':'once','name':'Allow','kind':'allow_once'}]}}),flush=True)
        decision=json.loads(sys.stdin.readline())
        assert decision['result']['outcome']['outcome']=='cancelled'
      facts['evidence']=open('evidence.txt').read()
      if data['question']=='SECRET':
        message('sec')
        message('ret ')
      message(json.dumps(facts))
      result={'stopReason':'end_turn'}
  elif method=='session/cancel': continue
  else: result={}
  print(json.dumps({'jsonrpc':'2.0','id':rid,'result':result}),flush=True)
`

type diagnosticFacts struct {
	Cwd       string                      `json:"cwd"`
	Home      string                      `json:"home"`
	PID       int                         `json:"pid"`
	Model     string                      `json:"model"`
	History   []sandboxdiagnostic.Message `json:"history"`
	Cancelled bool                        `json:"cancelled"`
	Evidence  string                      `json:"evidence"`
}

func diagnosticTestManager(t *testing.T, runtimeID string) (*Manager, string, string) {
	t.Helper()
	root, cwd := t.TempDir(), t.TempDir()
	script, record := filepath.Join(root, "diagnostic-fixture.py"), filepath.Join(root, "diagnostic-facts.json")
	if err := os.WriteFile(script, []byte("#!/usr/bin/env python3\n"+diagnosticFixture), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "evidence.txt"), []byte("real target evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_DIAGNOSTIC_FIXTURE_RECORD", record)
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{runtimeID: {script}},
		DiagnosticRuntimeID: runtimeID, DisableDiagnosticCodeMode: true, ResolveDiagnosticDirectory: func(context.Context, sandboxdiagnostic.Target) (string, error) { return cwd, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	return manager, cwd, record
}

func diagnosticRequest(question string) sandboxdiagnostic.Request {
	return sandboxdiagnostic.Request{DelegationID: "diagnosis-1", ContextID: "context-1", ParentDelegationID: "parent-1", UserID: "user-1", Question: question,
		Target:  sandboxdiagnostic.Target{Kind: "development", ID: "dev-1", OwnerID: "user-1", WorkspaceID: "ws-1", Generation: 7},
		Model:   &sandboxdiagnostic.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "frozen-model", ProviderID: "gateway"},
		History: []sandboxdiagnostic.Message{{Role: "user", Text: "prior diagnostic question"}, {Role: "assistant", Text: "prior evidence"}}}
}

func waitDiagnosticFacts(t *testing.T, path string, canceled bool) diagnosticFacts {
	t.Helper()
	var out diagnosticFacts
	testSessionPollUntil(t, 5*time.Second, 5*time.Millisecond, func() bool {
		data, err := os.ReadFile(path)
		var facts diagnosticFacts
		if err == nil && json.Unmarshal(data, &facts) == nil && facts.PID > 0 && (!canceled || facts.Cancelled) {
			out = facts
			return true
		}
		return false
	}, func() {
		t.Fatal("diagnostic fixture did not reach expected barrier")
	})
	return out
}

func assertDiagnosticClean(t *testing.T, manager *Manager, facts diagnosticFacts) {
	t.Helper()
	if _, err := os.Stat(facts.Home); !os.IsNotExist(err) {
		t.Fatalf("temporary home remains: %v", err)
	}
	if err := syscall.Kill(facts.PID, 0); err == nil {
		t.Fatal("diagnostic native process still exists")
	}
	entries, err := os.ReadDir(filepath.Join(manager.cfg.Root, ".agent-sidecars"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary state remains: entries=%v err=%v", entries, err)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.sidecars) != 0 || manager.sidecarStarting != 0 {
		t.Fatalf("diagnostic capacity not released: active=%d starting=%d", len(manager.sidecars), manager.sidecarStarting)
	}
}
