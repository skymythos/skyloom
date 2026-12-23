#!/usr/bin/env node
// 工作流回归：停用旧自动测试，不停用本地门禁；tag 只构建一次，Release 复用冒烟后的 digest。
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const YAML = require('yaml');

const root = path.resolve(__dirname, '../..');
const workflow = (name) => YAML.parse(fs.readFileSync(path.join(root, `.github/workflows/${name}.yml`), 'utf8'));
const retainedJobs = {
  'acp-sdk': ['billing', 'check'],
  'agent-skills': ['billing', 'layout'],
  providers: ['billing', 'changes', 'repo-checks', 'verify'],
  reachability: ['billing', 'check'],
};

const activeJobs = {
  quality: { triggers: ['push', 'pull_request', 'workflow_dispatch'], jobs: ['billing', 'changes', 'go', 'light'] },
  web: { triggers: ['push', 'pull_request', 'workflow_dispatch'], jobs: ['billing', 'build', 'test'] },
  'nightly-quality': {
    triggers: ['schedule', 'workflow_dispatch'],
    jobs: ['activity', 'billing', 'gate-and-reachability', 'race', 'web', 'mutation'],
  },
};

test('旧测试仅保留手动入口，主质量/前端/夜间工作流已按预期启用，所有原 job 都还在', () => {
  for (const [name, jobs] of Object.entries(retainedJobs)) {
    const doc = workflow(name);
    assert.deepEqual(Object.keys(doc.on), ['workflow_dispatch'], name);
    assert.deepEqual(Object.keys(doc.jobs), jobs, name);
  }
  for (const [name, spec] of Object.entries(activeJobs)) {
    const doc = workflow(name);
    assert.deepEqual(Object.keys(doc.on), spec.triggers, name);
    assert.deepEqual(Object.keys(doc.jobs), spec.jobs, name);
  }
  assert.match(workflow('agent-skills').jobs.layout.if, /event_name != 'pull_request'/);
});

test('tag 只有 Release 自动接管，镜像仍可手动或复用构建', () => {
  const release = workflow('release');
  const images = workflow('images');
  assert.deepEqual(release.on.push.tags, ['v*']);
  assert.equal(release.on.workflow_dispatch.inputs.tag.required, true);
  assert.equal(images.on.push, undefined);
  assert.ok('workflow_dispatch' in images.on);
  assert.equal(images.on.workflow_call.inputs.source_commit.required, true);
  assert.deepEqual(Object.keys(images.on.workflow_call.outputs), ['toolchain', 'control_plane', 'runtime']);
  assert.equal(release.jobs.images.uses, './.github/workflows/images.yml');
  assert.equal(release.jobs.images.with.source_commit, '${{ needs.prepare.outputs.commit }}');
  const shell = Object.values(release.jobs).flatMap((job) => job.steps || []).map((step) => step.run || '').join('\n');
  assert.doesNotMatch(shell, /build-release\.sh build|docker build/);
  assert.doesNotMatch(shell, /\$\{\{[^}]*inputs\.tag/);
});

test('只有发布 job 有 contents:write，checkout/产物/action 均有约束', () => {
  const release = workflow('release');
  assert.equal(release.permissions.contents, 'read');
  for (const [name, job] of Object.entries(release.jobs)) {
    assert.equal(job.permissions?.contents === 'write', name === 'publish');
  }
  assert.equal(release.jobs.images.permissions.packages, 'write');
  assert.deepEqual(release.jobs.publish.needs, ['prepare', 'images']);
  assert.equal(release.jobs.publish.steps[0].with.ref, '${{ needs.prepare.outputs.commit }}');
  assert.equal(release.jobs.prepare.steps[0].with['fetch-depth'], 0);
  assert.equal(release.jobs.publish.steps[0].with['persist-credentials'], false);
  assert.notEqual(release.concurrency.group, workflow('images').concurrency.group);
  assert.equal(release.concurrency['cancel-in-progress'], false);
  for (const name of ['release', 'images', 'quality', 'web']) {
    for (const job of Object.values(workflow(name).jobs)) {
      for (const step of job.steps || []) {
        if (step.uses && !step.uses.startsWith('./')) assert.match(step.uses, /@[a-f0-9]{40}$/, step.uses);
      }
    }
  }
});

test('冒烟失败不能交付 digest，发布脚本不包含部署操作', () => {
  const images = workflow('images');
  const publish = images.jobs.publish;
  const checkout = publish.steps.find((step) => step.uses?.startsWith('actions/checkout@'));
  assert.equal(checkout.with.ref, '${{ inputs.source_commit || github.sha }}');
  const smoke = publish.steps.find((step) => step.name === '冒烟检查');
  assert.ok(smoke.run.includes('smoke-control-plane-image.sh "$CONTROL_PLANE"'));
  assert.ok(smoke.run.includes('smoke-runtime-image.sh "$RUNTIME"'));
  assert.equal(smoke['continue-on-error'], undefined);
  const release = workflow('release');
  assert.equal(release.jobs.publish.if, undefined);
  const shell = release.jobs.publish.steps.map((step) => step.run || '').join('\n');
  assert.doesNotMatch(shell, /kubectl|helm upgrade|helm install|KUBECONFIG/);
  assert.equal(release.jobs.publish.env.RUNTIME, '${{ needs.images.outputs.runtime }}');
});
