package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFrontendAppJS_ModelTierGroupingAndFiltering(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping frontend app.js unit test")
	}

	appJSBytes, err := embeddedDistFS.ReadFile("dist/app.js")
	if err != nil {
		t.Fatalf("failed to read embedded dist/app.js: %v", err)
	}

	harness := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

const appCode = fs.readFileSync(process.argv[2], 'utf8');
const hooks = {};
const noop = () => {};
const fakeElement = () => ({
  classList: { add: noop, remove: noop, toggle: noop },
  setAttribute: noop,
  addEventListener: noop,
  querySelector: () => null,
  querySelectorAll: () => [],
  appendChild: noop,
  style: {},
  innerHTML: '',
});

const fakeElementsById = {};
const getOrCreateById = (id) => {
  if (!fakeElementsById[id]) {
    fakeElementsById[id] = fakeElement();
  }
  return fakeElementsById[id];
};

const sandbox = {
  console,
  Math,
  Date,
  Map,
  Set,
  Array,
  Object,
  String,
  Number,
  Boolean,
  RegExp,
  JSON,
  URL,
  Promise,
  setTimeout,
  clearTimeout,
  setInterval: () => 0,
  clearInterval: noop,
  requestAnimationFrame: noop,
  localStorage: { getItem: () => 'false', setItem: noop },
  fetch: async () => ({ ok: false, status: 500, json: async () => ({}) }),
  window: { addEventListener: noop, location: { origin: 'http://127.0.0.1:8080' } },
  document: {
    body: { classList: { add: noop, remove: noop, toggle: noop } },
    getElementById: (id) => getOrCreateById(id),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener: noop,
    createElement: () => fakeElement(),
    createElementNS: () => fakeElement(),
  },
  __antigravityTestHooks: hooks,
};
sandbox.globalThis = sandbox;

vm.runInNewContext(appCode, sandbox, { filename: 'dist/app.js' });

// 1. parseModelTierInfo checks
const tierCases = [
  [{ model_id: 'gemini-4-hydrogen-high', display_name: 'Gemini 4 Hydrogen (High)' }, 'Gemini 4 Hydrogen', 'High'],
  [{ model_id: 'gemini-4-hydrogen-high', display_name: 'Gemini 4 Hydrogen (High) (gemini-4-hydrogen-high)' }, 'Gemini 4 Hydrogen', 'High'],
  [{ model_id: 'gemini-4-hydrogen-xhigh', display_name: 'Gemini 4 Hydrogen (gemini-4-hydrogen-xhigh)' }, 'Gemini 4 Hydrogen', 'XHigh'],
  [{ model_id: 'gemini-4-hydrogen-high-tiered', display_name: 'Gemini 4 Hydrogen (High Tiered)' }, 'Gemini 4 Hydrogen', 'High Tiered'],
  [{ model_id: 'gemini-4-hydrogen-xhigh-tiered', display_name: 'Gemini 4 Hydrogen (XHigh Tiered)' }, 'Gemini 4 Hydrogen', 'XHigh Tiered'],
  [{ model_id: 'gemini-4-hydrogen-high-tiered', display_name: 'Gemini 4 Hydrogen (High) (High Tiered)' }, 'Gemini 4 Hydrogen', 'High Tiered'],
  [{ model_id: 'gemini-3.8-flash-med', display_name: 'Gemini 3.8 Flash (gemini-3.8-flash-med)' }, 'Gemini 3.8 Flash', 'Med'],
  [{ model_id: 'gemini-3.8-flash-tiered', display_name: 'gemini-3.8-flash-tiered' }, 'Gemini 3.8 Flash', 'Tiered'],
  [{ model_id: 'claude-sonnet-4-6', display_name: 'Claude Sonnet 4.6 (Thinking)' }, 'Claude Sonnet 4.6', 'Think'],
  [{ model_id: 'orchestrator-v1', display_name: 'Orchestrator (orchestrator-v1)' }, 'Orchestrator', 'Std'],
  [{ model_id: 'gemini-2.5-flash', display_name: 'Gemini 3.5 Flash Lite (gemini-2.5-flash)' }, 'Gemini 3.5 Flash Lite', 'Std'],
  [{ model_id: 'gemini-2.5-flash-lite', display_name: 'Gemini 3.5 Flash Lite (gemini-2.5-flash-lite)' }, 'Gemini 3.5 Flash Lite', 'Lite'],
  [{ model_id: 'gemini-2.5-flash-thinking', display_name: 'Gemini 3.5 Flash Lite (gemini-2.5-flash-thinking)' }, 'Gemini 3.5 Flash Lite', 'Think'],
];

for (const [rule, wantBase, wantTier] of tierCases) {
  const got = hooks.parseModelTierInfo(rule);
  assert.strictEqual(got.baseName, wantBase, 'baseName mismatch for ' + JSON.stringify(rule));
  assert.strictEqual(got.tier, wantTier, 'tier mismatch for ' + JSON.stringify(rule));
}

// 2. getVisibleAccountModelRules filtering
const filtered = hooks.getVisibleAccountModelRules({
  model_rules: [
    { model_id: 'live-model', discovered: true },
    { model_id: 'stale-model', discovered: false },
  ],
});
assert.deepStrictEqual(filtered.map(r => r.model_id), ['live-model']);

const legacyFailOpen = hooks.getVisibleAccountModelRules({
  model_rules: [
    { model_id: 'manual-1' },
    { model_id: 'manual-2', discovered: false },
  ],
});
assert.deepStrictEqual(legacyFailOpen.map(r => r.model_id), ['manual-1', 'manual-2']);

// 3. Account card grouping, badge ordering, Std suppression, and stale exclusion
const paidAcc = {
  id: 'acc-paid-1234',
  email: 'paid@example.com',
  status: 'active',
  is_active: true,
  active_models: [],
  active_categories: ['claude_gpt', 'gemini'],
  disabled_categories: [],
  buckets: [],
  model_rules: [
    { model_id: 'gemini-4-hydrogen-low', display_name: 'Gemini 4 Hydrogen (Low)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-med', display_name: 'Gemini 4 Hydrogen (Medium)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen', display_name: 'Gemini 4 Hydrogen (gemini-4-hydrogen)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-high', display_name: 'Gemini 4 Hydrogen (High) (gemini-4-hydrogen-high)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-tiered-high', display_name: 'Gemini 4 Hydrogen (High Tiered)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-xhigh', display_name: 'Gemini 4 Hydrogen (gemini-4-hydrogen-xhigh)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-tiered-xhigh', display_name: 'Gemini 4 Hydrogen (XHigh Tiered)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-orchestrator', display_name: 'Orchestrator (gemini-orchestrator)', category: 'gemini', enabled: true, discovered: true },
  ],
};
const freeAcc = {
  id: 'acc-free-5678',
  email: 'free@example.com',
  status: 'active',
  is_active: false,
  active_categories: [],
  active_models: ['gemini-4-hydrogen-sonar'],
  disabled_categories: [],
  buckets: [],
  model_rules: [
    { model_id: 'gemini-4-hydrogen-sonar', display_name: 'Gemini 4 Hydrogen Sonar', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen', display_name: 'Gemini 4 Hydrogen', category: 'gemini', enabled: true, discovered: false },
  ],
};

hooks.setAccountsData([paidAcc, freeAcc]);
hooks.setAppConfig({ model_primary: 'gemini-2.5-pro', model_secondary: 'gemini-2.5-flash', fallback_secondary_enabled: false });

const exclusiveMap = hooks.computeExclusiveModelMap();
const hydrogenProviders = exclusiveMap.baseNameProviders.get('gemini 4 hydrogen');
assert.ok(hydrogenProviders && hydrogenProviders.size === 1 && hydrogenProviders.has('acc-paid-1234'),
  'stale discovered=false rule on freeAcc must not block Pool Route exclusivity for paidAcc');

const paidCard = hooks.createAccountCard(paidAcc, exclusiveMap);
const rowMatches = paidCard.innerHTML.match(/class="model-rule-row"/g) || [];
assert.strictEqual(rowMatches.length, 2, 'expected 2 collapsed model rows (Gemini 4 Hydrogen + Orchestrator), got ' + rowMatches.length);
assert.ok(paidCard.innerHTML.includes('Models (2)'), 'expected Gemini header to count Models (2)');
const ruleNames = [...paidCard.innerHTML.matchAll(/class="model-rule-name">([^<]+)<\/span>/g)].map(m => m[1].trim());
assert.deepStrictEqual(ruleNames, ['Gemini 4 Hydrogen', 'Orchestrator']);

// Verify badge ordering on Gemini 4 Hydrogen row
const hydrogenSection = paidCard.innerHTML.split('Orchestrator')[0];
const badgeMatches = [...hydrogenSection.matchAll(/class="model-tier-badge"[^>]*>\s*([^<\n]+?)\s*<\/span>/g)].map(m => m[1].trim());
assert.deepStrictEqual(badgeMatches, ['Low', 'Med', 'Std', 'High', 'High Tiered', 'XHigh', 'XHigh Tiered']);
assert.ok(hydrogenSection.includes('Pool Route ⚡'), 'expected Pool Route badge on Gemini 4 Hydrogen');

// Verify solo Orchestrator suppresses spurious Std badge
const orchestratorSection = paidCard.innerHTML.split('Orchestrator')[1] || '';
assert.ok(!orchestratorSection.includes('model-tier-badge'), 'solo Orchestrator must not render a spurious Std badge');

// Verify Orchestrator (Argon), (Carbon), (Neon) stay distinct rows with tier === ''
const orchArgon = hooks.parseModelTierInfo({ model_id: 'gemini-pro-orchestrator-argon', display_name: 'Orchestrator (Argon)' });
const orchCarbon = hooks.parseModelTierInfo({ model_id: 'gemini-pro-orchestrator', display_name: 'Orchestrator (Carbon)' });
const orchNeon = hooks.parseModelTierInfo({ model_id: 'gemini-pro-orchestrator-neon', display_name: 'Orchestrator (Neon)' });
assert.strictEqual(orchArgon.baseName, 'Orchestrator (Argon)');
assert.strictEqual(orchArgon.tier, '');
assert.strictEqual(orchCarbon.baseName, 'Orchestrator (Carbon)');
assert.strictEqual(orchCarbon.tier, '');
assert.strictEqual(orchNeon.baseName, 'Orchestrator (Neon)');
assert.strictEqual(orchNeon.tier, '');

// Verify 2 categories on paidCard (ROUTING (2/2), no Gemini 4 Argon card)
assert.ok(paidCard.innerHTML.includes('ROUTING (2/2)'), 'expected ROUTING (2/2) badge on paidCard');
assert.ok(!paidCard.innerHTML.includes('data-category-group="gemini_argon"'), 'expected no gemini_argon category group');

// Verify gemini-4-argon-high renders inside Gemini Models group (not a separate card)
const argonAcc = {
  ...paidAcc,
  model_rules: [
    ...paidAcc.model_rules,
    { model_id: 'gemini-4-argon-high', display_name: 'Gemini 4 Argon (High)', category: 'gemini', enabled: true, discovered: true },
  ],
};
const argonCard = hooks.createAccountCard(argonAcc, exclusiveMap);
assert.ok(!argonCard.innerHTML.includes('data-category-group="gemini_argon"'), 'expected no separate gemini_argon card');
const geminiGroupHtml = argonCard.innerHTML.split('data-category-group="gemini"')[1] || '';
assert.ok(geminiGroupHtml.includes('Gemini 4 Argon'), 'expected Gemini 4 Argon row inside Gemini Models group');

// Verify stale discovered=false model is hidden on freeAcc card and model priority pin renders
const freeCard = hooks.createAccountCard(freeAcc, exclusiveMap);
assert.ok(freeCard.innerHTML.includes('Gemini 4 Hydrogen Sonar'), 'expected live model on free card');
assert.ok(freeCard.innerHTML.includes('Models (1)'), 'expected stale discovered=false model hidden from Models count');
assert.ok(freeCard.innerHTML.includes('model-rule-row is-model-pinned'), 'expected is-model-pinned row class on pinned model');
assert.ok(freeCard.innerHTML.includes('model-pin-btn is-pinned'), 'expected is-pinned button class on pinned model');
assert.ok(freeCard.innerHTML.includes('● Priority'), 'expected active Priority pill label');
assert.ok(freeCard.innerHTML.includes('ROUTING (1 MODEL)'), 'expected ROUTING (1 MODEL) header badge when only model pin is active');
assert.ok(paidCard.innerHTML.includes('AI Pro · $20/mo'), 'expected account plan badge in card header');

// 3b. Flash Lite disambiguation, grouped ROUTING count, case-insensitive pins, Gemini-only EXHAUSTED, and refresh days
assert.strictEqual(hooks.formatRefreshDuration(123 * 3600 + 9 * 60), '5d 3h 9m');
assert.strictEqual(hooks.formatRefreshDuration(2 * 3600 + 15 * 60), '2h 15m');

const groupedPinAcc = {
  id: 'acc-grouped-9999',
  email: 'grouped@example.com',
  status: 'active',
  is_active: false,
  active_categories: [],
  active_models: [
    'gemini-2.5-flash',
    'gemini-2.5-flash-thinking',
    'gemini-4-hydrogen-low',
    'gemini-4-hydrogen-med',
    'gemini-4-hydrogen-high',
    'gemini-4-hydrogen-sonar',
    'stale-pruned-model-1',
    'stale-pruned-model-2',
    'stale-pruned-model-3',
  ],
  disabled_categories: [],
  buckets: [
    { bucket_id: 'gemini-5h', display_name: 'Gemini Models (5h)', window: '5h', remaining_fraction: 1.0 },
    { bucket_id: 'gemini-weekly', display_name: 'Gemini Models (weekly)', window: 'weekly', remaining_fraction: 0.58, reset_time: new Date(Date.now() + (123 * 3600 + 9 * 60) * 1000).toISOString() },
  ],
  model_rules: [
    { model_id: 'models/Gemini-2.5-Flash', display_name: 'Gemini 3.5 Flash Lite (gemini-2.5-flash)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-2.5-flash-thinking', display_name: 'Gemini 3.5 Flash Lite (Thinking)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-low', display_name: 'Gemini 4 Hydrogen (Low)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-med', display_name: 'Gemini 4 Hydrogen (Med)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-high', display_name: 'Gemini 4 Hydrogen (High)', category: 'gemini', enabled: true, discovered: true },
    { model_id: 'gemini-4-hydrogen-sonar', display_name: 'Gemini 4 Hydrogen Sonar', category: 'gemini', enabled: true, discovered: true },
  ],
};
const groupedCard = hooks.createAccountCard(groupedPinAcc, exclusiveMap);
assert.ok(groupedCard.innerHTML.includes('Models (3)'), 'expected Models (3) on groupedPinAcc');
assert.ok(groupedCard.innerHTML.includes('ROUTING (3 MODELS)'), 'expected ROUTING (3 MODELS) counting grouped rows, not raw/stale IDs');
assert.ok(groupedCard.innerHTML.includes('5d 3h'), 'expected weekly refresh duration formatted with days');
const flashLiteSection = groupedCard.innerHTML.split('Gemini 4 Hydrogen')[0];
const flashLiteBadges = [...flashLiteSection.matchAll(/class="model-tier-badge"[^>]*>\s*([^<\n]+?)\s*<\/span>/g)].map(m => m[1].trim());
assert.deepStrictEqual(flashLiteBadges, ['Std', 'Think'], 'expected Std and Think badges without bogus 2.5 tier');

const geminiOnlyExhaustedAcc = {
  id: 'acc-gem-exh',
  email: 'gemexh@example.com',
  status: 'active',
  is_active: false,
  active_categories: [],
  active_models: [],
  disabled_categories: [],
  buckets: [
    { bucket_id: 'gemini-5h', display_name: 'Gemini Models (5h)', window: '5h', remaining_fraction: 0.0, reset_time: new Date(Date.now() + 3600 * 1000).toISOString() },
  ],
  model_rules: [],
};
const gemExhCard = hooks.createAccountCard(geminiOnlyExhaustedAcc, exclusiveMap);
assert.ok(gemExhCard.innerHTML.includes('EXHAUSTED'), 'expected EXHAUSTED badge when only tracked category bucket is depleted');

// 3c. in_picker separation into Legacy / Background Models drawer + sibling tier promotion + tab/chat exclusion + unentitled empty category UX
const pickerAwareAcc = {
  id: 'acc-picker-7777',
  email: 'picker@example.com',
  status: 'active',
  is_active: false,
  active_categories: [],
  active_models: ['gemini-4-hydrogen-high', 'gemini-4-hydrogen-tiered-high', 'gemini-2.5-flash'],
  disabled_categories: [],
  buckets: [
    { bucket_id: 'gemini-5h', display_name: 'Gemini Models (5h)', window: '5h', remaining_fraction: 1.0 },
  ],
  model_rules: [
    { model_id: 'gemini-4-hydrogen-low', display_name: 'Gemini 4 Hydrogen (Low)', category: 'gemini', enabled: true, discovered: true, in_picker: true },
    { model_id: 'gemini-4-hydrogen-high', display_name: 'Gemini 4 Hydrogen (High)', category: 'gemini', enabled: true, discovered: true, in_picker: true },
    { model_id: 'gemini-4-hydrogen-tiered-high', display_name: 'Gemini 4 Hydrogen (High Tiered)', category: 'gemini', enabled: true, discovered: true, in_picker: false },
    { model_id: 'gemini-4-hydrogen-tiered-xhigh', display_name: 'Gemini 4 Hydrogen (XHigh Tiered)', category: 'gemini', enabled: true, discovered: true, in_picker: false },
    { model_id: 'gemini-2.5-flash', display_name: 'Gemini 3.5 Flash Lite (gemini-2.5-flash)', category: 'gemini', enabled: true, discovered: true, in_picker: false },
    { model_id: 'gemini-2.5-flash-lite', display_name: 'Gemini 3.5 Flash Lite (gemini-2.5-flash-lite)', category: 'gemini', enabled: true, discovered: true, in_picker: false },
    { model_id: 'gemini-2.5-flash-thinking', display_name: 'Gemini 3.5 Flash Lite (Thinking)', category: 'gemini', enabled: true, discovered: true, in_picker: false },
    { model_id: 'tab_flash_lite_preview', display_name: 'tab_flash_lite_preview', category: 'gemini', enabled: true, discovered: true, in_picker: false },
    { model_id: 'chat_20706', display_name: 'chat_20706', category: 'gemini', enabled: true, discovered: true, in_picker: false },
  ],
};
const pickerCard = hooks.createAccountCard(pickerAwareAcc, exclusiveMap);
assert.ok(pickerCard.innerHTML.includes('Models (1)'), 'expected main Models (1) to count only picker family');
assert.ok(pickerCard.innerHTML.includes('ROUTING (2 MODELS)'), 'expected ROUTING (2 MODELS) without double-counting Hydrogen sibling tiers');
const mainSectionHtml = pickerCard.innerHTML.split('internal-models-drawer')[0] || '';
const mainBadges = [...mainSectionHtml.matchAll(/class="model-tier-badge"[^>]*>\s*([^<\n]+?)\s*<\/span>/g)].map(m => m[1].trim());
assert.deepStrictEqual(mainBadges, ['Low', 'High', 'High Tiered', 'XHigh Tiered'], 'expected non-picker sibling tiers promoted into main Gemini 4 Hydrogen row');
assert.ok(pickerCard.innerHTML.includes('internal-models-drawer'), 'expected non-picker legacy models in collapsed drawer');
assert.ok(pickerCard.innerHTML.includes('Legacy / Background Models (1)'), 'expected drawer summary with legacy group count');
assert.ok(pickerCard.innerHTML.includes('● 1 pinned'), 'expected pinned indicator on collapsed legacy drawer summary');
const drawerHtml = pickerCard.innerHTML.split('internal-models-drawer')[1] || '';
assert.ok(!drawerHtml.includes('Gemini 4 Hydrogen'), 'Gemini 4 Hydrogen must not duplicate inside legacy drawer');
assert.ok(!drawerHtml.includes('tab_flash_lite_preview') && !drawerHtml.includes('chat_20706'), 'tab_* and chat_* endpoints must be excluded from drawer');
const drawerBadges = [...drawerHtml.matchAll(/class="model-tier-badge"[^>]*>\s*([^<\n]+?)\s*<\/span>/g)].map(m => m[1].trim());
assert.deepStrictEqual(drawerBadges, ['Std', 'Lite', 'Think'], 'expected Std, Lite, Think badges inside legacy drawer');
assert.ok(pickerCard.innerHTML.includes('bucket-unentitled'), 'expected unentitled Claude/GPT category on Gemini-only account');
assert.ok(pickerCard.innerHTML.includes('Not Entitled'), 'expected Not Entitled pill on empty unentitled category');
assert.ok(pickerCard.innerHTML.includes('No Claude &amp; GPT entitlement on this account'), 'expected empty unentitled placeholder note');
assert.ok(pickerCard.innerHTML.includes('data-category-group="claude_gpt" data-in-pool="false"'), 'expected unentitled category excluded from pool');
assert.ok(pickerCard.innerHTML.includes('data-category="gemini"') && pickerCard.innerHTML.includes('Activate Gemini'), 'expected single-category Activate Gemini button on Gemini-only account');
assert.ok(!pickerCard.innerHTML.includes('Activate All Categories'), 'Gemini-only account must not offer Activate All Categories');

// 4. Plan Value formatting helpers
assert.strictEqual(hooks.formatUSD(12.345), '$12.35');
assert.strictEqual(hooks.formatUSD(0.0042), '$0.0042');
assert.strictEqual(hooks.formatUSD(null), '--');
assert.strictEqual(hooks.formatMultiplier(5.26), '5.3x');
assert.strictEqual(hooks.formatPlanBadge('ai_ultra', 250), 'AI Ultra · $250/mo');
assert.strictEqual(hooks.formatPlanBadge('free', 0), 'Free · $0/mo');
assert.ok(hooks.formatConfidenceBadge('high').includes('conf-high'));

// 5. renderPlanValueReport: benchmark Edit action, Legacy badge on unknown model, cohort spread, legacy hero note
hooks.renderPlanValueReport({
  pool_summary: {
    realized_api_usd: 120.5,
    total_requests: 500,
    total_tokens: 1500000,
    legacy_unpriced_requests: 42,
    avg_claude_5h_cap_usd: 12.0,
    avg_claude_weekly_cap_usd: 50.0,
    min_claude_weekly_cap_usd: 40.0,
    max_claude_weekly_cap_usd: 60.0,
    claude_weekly_confidence: 'medium',
    claude_observed_delta: 0.25,
    cache_hit_rate: 0.9,
  },
  benchmarks: [
    { id: 'agy-ai-pro-claude', plan_name: 'AGY AI Pro (Claude/GPT pool)', monthly_cost_usd: 20, window_5h_api_usd: 12, weekly_api_usd: 50, est_monthly_api_usd: 214.29, value_per_dollar: 10.7, is_measured: true, confidence: 'medium' },
    { id: 'claude-pro', provider: 'Anthropic', plan_name: 'Claude Pro', monthly_cost_usd: 20, window_5h_api_usd: 10, weekly_api_usd: 50, est_monthly_api_usd: 214.29, value_per_dollar: 10.7, is_measured: false },
  ],
  by_account: [
    { email: 'a@example.com', plan_tier: 'ai_pro', monthly_cost_usd: 20, realized_api_usd: 80.0, realized_multiplier: 4.0, cache_hit_rate: 0.9, calibrations: [] },
  ],
  by_model: [
    { model: 'gemini-4-hydrogen', requests: 100, uncached_input_tokens: 1000, cached_input_tokens: 9000, output_tokens: 500, thoughts_tokens: 0, cache_hit_rate: 0.9, api_value_usd: 10.0, priced: true, pricing_pattern: 'gemini-4-hydrogen' },
    { model: 'unknown', requests: 42, uncached_input_tokens: 500, cached_input_tokens: 0, output_tokens: 100, thoughts_tokens: 0, cache_hit_rate: 0.0, api_value_usd: 0, priced: false },
  ],
  pricing_catalog: [],
});

const benchHTML = getOrCreateById('value-benchmarks-body').innerHTML;
assert.ok(benchHTML.includes('btn-edit-benchmark" data-id="claude-pro"'), 'expected Edit button on competitor row');
assert.ok(!benchHTML.includes('data-id="agy-ai-pro-claude"'), 'measured AGY row must not render Edit button');

const modelsHTML = getOrCreateById('value-models-body').innerHTML;
assert.ok(modelsHTML.includes('Legacy</span>'), 'unknown model row should render Legacy badge');
assert.ok(!modelsHTML.includes('data-pattern="unknown"'), 'unknown model row must not render Set Price button');

const claudeSubText = getOrCreateById('val-claude-sub').textContent;
assert.ok(claudeSubText.includes('Seats $40.00'), 'expected cohort spread in #val-claude-sub, got: ' + claudeSubText);
const realizedSubText = getOrCreateById('val-realized-sub').textContent;
assert.ok(realizedSubText.includes('42 legacy reqs excl.'), 'expected legacy count note in #val-realized-sub, got: ' + realizedSubText);
const accHTML = getOrCreateById('value-accounts-body').innerHTML;
assert.ok(accHTML.includes('(4.0x)'), 'expected realized multiplier in per-account table');
`

	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "app.js")
	testPath := filepath.Join(tmpDir, "run_test.js")

	if err := os.WriteFile(appPath, appJSBytes, 0o600); err != nil {
		t.Fatalf("write temp app.js: %v", err)
	}
	if err := os.WriteFile(testPath, []byte(harness), 0o600); err != nil {
		t.Fatalf("write temp test script: %v", err)
	}

	cmd := exec.Command(nodeBin, testPath, appPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node frontend test failed: %v\noutput:\n%s", err, strings.TrimSpace(string(out)))
	}
}

func TestFrontendStyleCSS_TokensAndTierBadgeWrapping(t *testing.T) {
	cssBytes, err := embeddedDistFS.ReadFile("dist/style.css")
	if err != nil {
		t.Fatalf("failed to read embedded dist/style.css: %v", err)
	}
	css := string(cssBytes)

	for _, token := range []string{"--text-tertiary:", "--bg-hover:", "--color-primary:"} {
		if !strings.Contains(css, token) {
			t.Errorf("expected CSS custom property %q to be defined in dist/style.css", token)
		}
	}

	idx := strings.Index(css, ".model-tier-badges {")
	if idx < 0 {
		t.Fatal("expected .model-tier-badges rule in dist/style.css")
	}
	end := strings.Index(css[idx:], "}")
	if end < 0 {
		t.Fatal("unterminated .model-tier-badges rule in dist/style.css")
	}
	block := css[idx : idx+end]
	if !strings.Contains(block, "flex-wrap: wrap") {
		t.Errorf("expected .model-tier-badges to allow wrapping (flex-wrap: wrap), got:\n%s", block)
	}

	// Verify @media (min-width: 960px) subgrid rule appears AFTER base .account-card and .quota-matrix rules
	cardIdx := strings.Index(css, "\n.account-card {")
	matrixIdx := strings.Index(css, "\n.quota-matrix {")
	subgridIdx := strings.Index(css, "grid-template-rows: subgrid;")
	if cardIdx < 0 || matrixIdx < 0 || subgridIdx < 0 {
		t.Fatalf("missing expected rules (card=%d, matrix=%d, subgrid=%d)", cardIdx, matrixIdx, subgridIdx)
	}
	if subgridIdx < cardIdx || subgridIdx < matrixIdx {
		t.Errorf("expected subgrid media query (idx=%d) to appear after .account-card (idx=%d) and .quota-matrix (idx=%d)", subgridIdx, cardIdx, matrixIdx)
	}
	subgridBlock := css[subgridIdx-120 : subgridIdx+180]
	if !strings.Contains(subgridBlock, "grid-template-columns: minmax(0, 1fr);") || !strings.Contains(subgridBlock, "justify-content: stretch;") {
		t.Errorf("expected subgrid .account-card to enforce full-width column and stretch justification, got:\n%s", subgridBlock)
	}
	if !strings.Contains(css, ".quota-group.bucket-unentitled") {
		t.Errorf("expected .quota-group.bucket-unentitled style in dist/style.css")
	}
	if strings.Contains(css, ".model-rule-fallback {") {
		t.Errorf("expected dead .model-rule-fallback rule to be removed from dist/style.css")
	}
}

func TestFrontendAppJS_VerificationRequiredAlertAndSanitization(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping frontend app.js unit test")
	}

	appJSBytes, err := embeddedDistFS.ReadFile("dist/app.js")
	if err != nil {
		t.Fatalf("failed to read embedded dist/app.js: %v", err)
	}

	harness := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

const appCode = fs.readFileSync(process.argv[2], 'utf8');
const hooks = {};
const noop = () => {};
const fakeElement = () => ({
  classList: {
    _set: new Set(),
    add(...cls) { cls.forEach(c => this._set.add(c)); },
    remove(...cls) { cls.forEach(c => this._set.delete(c)); },
    contains(c) { return this._set.has(c); },
    toggle: noop,
  },
  setAttribute: noop,
  addEventListener: noop,
  querySelector: () => null,
  querySelectorAll: () => [],
  appendChild: noop,
  style: {},
  innerHTML: '',
});

const fakeElementsById = {};
const getOrCreateById = (id) => {
  if (!fakeElementsById[id]) {
    fakeElementsById[id] = fakeElement();
  }
  return fakeElementsById[id];
};

const sandbox = {
  console,
  Math,
  Date,
  Map,
  Set,
  Array,
  Object,
  String,
  Number,
  Boolean,
  RegExp,
  JSON,
  URL,
  Promise,
  setTimeout: () => 0,
  clearTimeout: noop,
  setInterval: () => 0,
  clearInterval: noop,
  requestAnimationFrame: noop,
  localStorage: { getItem: () => 'false', setItem: noop },
  fetch: async () => ({ ok: false, status: 500, json: async () => ({}) }),
  window: { addEventListener: noop, location: { origin: 'http://127.0.0.1:8080' } },
  document: {
    body: { classList: { add: noop, remove: noop, toggle: noop } },
    getElementById: (id) => getOrCreateById(id),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener: noop,
    createElement: () => fakeElement(),
    createElementNS: () => fakeElement(),
  },
  __antigravityTestHooks: hooks,
};
sandbox.globalThis = sandbox;

vm.runInNewContext(appCode, sandbox, { filename: 'dist/app.js' });

// 1. URL scheme sanitization
assert.strictEqual(hooks.isSafeHttpsUrl('https://accounts.google.com/signin/continue?sarp=1'), true);
assert.strictEqual(hooks.isSafeHttpsUrl('javascript:alert(1)'), false);
assert.strictEqual(hooks.isSafeHttpsUrl('data:text/html,<script>alert(1)</script>'), false);
assert.strictEqual(hooks.isSafeHttpsUrl('http://accounts.google.com/insecure'), false);
assert.strictEqual(hooks.isSafeHttpsUrl(''), false);
assert.strictEqual(hooks.isSafeHttpsUrl(null), false);

// 2. extractVerificationInfo strips unsafe URLs and preserves valid https URLs
const unsafeEvt = {
  type: 'error',
  account_id: 'acc-1',
  message: 'Verification required',
  details: {
    validation_required: true,
    account_email: 'user1@gmail.com',
    validation_url: 'javascript:alert(1)',
    appeal_url: 'http://evil.example/appeal',
  },
};
const unsafeInfo = hooks.extractVerificationInfo(unsafeEvt);
assert.ok(unsafeInfo);
assert.strictEqual(unsafeInfo.validationUrl, '');
assert.strictEqual(unsafeInfo.appealUrl, '');

// 3. handleVerificationStateFromEvent adds, updates in-place, and auto-clears on tokens_captured
hooks.clearPendingVerifications();
const verifyEvt = {
  type: 'error',
  account_id: 'acc-verify',
  message: 'Verification required for verify@gmail.com (gemini-4-hydrogen): Verify your account to continue.',
  timestamp: '2026-12-03T20:00:00Z',
  details: {
    validation_required: true,
    account_email: 'verify@gmail.com',
    requested_model: 'gemini-4-hydrogen',
    validation_url: 'https://accounts.google.com/signin/continue?test=1',
    validation_url_text: 'Verify Account',
  },
};
hooks.handleVerificationStateFromEvent(verifyEvt, false);
assert.strictEqual(hooks.getPendingVerifications().length, 1);
assert.strictEqual(hooks.getPendingVerifications()[0].validationUrl, 'https://accounts.google.com/signin/continue?test=1');
assert.ok(fakeElementsById['verification-alert-banner'].innerHTML.includes('https://accounts.google.com/signin/continue?test=1'));
assert.ok(!fakeElementsById['verification-alert-banner'].classList.contains('hidden'));

// Repeated event for same account updates in place
hooks.handleVerificationStateFromEvent({ ...verifyEvt, timestamp: '2026-12-03T20:01:00Z' }, false);
assert.strictEqual(hooks.getPendingVerifications().length, 1);

// Successful tokens_captured for that account auto-clears the alert
hooks.handleVerificationStateFromEvent({ type: 'tokens_captured', account_id: 'acc-verify' }, true);
assert.strictEqual(hooks.getPendingVerifications().length, 0);
assert.ok(fakeElementsById['verification-alert-banner'].classList.contains('hidden'));
`

	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "app.js")
	harnessPath := filepath.Join(tmpDir, "harness.js")
	if err := os.WriteFile(appPath, appJSBytes, 0o600); err != nil {
		t.Fatalf("write temp app.js: %v", err)
	}
	if err := os.WriteFile(harnessPath, []byte(harness), 0o600); err != nil {
		t.Fatalf("write temp harness.js: %v", err)
	}

	cmd := exec.Command(nodeBin, harnessPath, appPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("frontend verification alert test failed: %v\noutput:\n%s", err, string(out))
	}
}
