// Antigravity Account Switcher - Production Dashboard Application
// Server-driven • Offline-first • Tabular-nums • Zero-clipping Tooltip
(function () {
  'use strict';

  // Application State
  let currentPeriod = 'lifetime';
  let currentValuePeriod = 'week';
  let lastPlanValueReport = null;
  let eventSource = null;
  let rawTimelineData = [];
  let rawAccountsData = [];
  let rawModelsData = [];
  let rawCategoryModes = { claude_gpt: 'pool', gemini: 'pool' };
  let currentAppConfig = {
    model_primary: 'gemini-2.5-pro',
    model_secondary: 'gemini-2.5-flash',
    fallback_secondary_enabled: false
  };
  let allEvents = [];
  let currentLogFilter = 'all';
  let logsSearchQuery = '';
  let isStreamPaused = false;
  let isLogsExpanded = false;
  let pausedNewCount = 0;
  let isUserScrolledUp = false;
  let selectedColumnIndex = -1;

  // Privacy Mode State (Persistent in localStorage)
  const PRIVACY_STORAGE_KEY = 'antigravity_privacy_mode';
  let isPrivacyMode = localStorage.getItem(PRIVACY_STORAGE_KEY) === 'true';
  const EMAIL_REGEX = /[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}/g;

  // DOM Elements
  const logsContainer = document.getElementById('logs-container');
  const accountsGrid = document.getElementById('accounts-grid');
  const toastContainer = document.getElementById('toast-container');
  const chartCard = document.getElementById('timeline-chart-card');
  const chartViewport = document.getElementById('chart-viewport');
  const barsTrack = document.getElementById('bars-track');
  const chartInspector = document.getElementById('chart-inspector');
  const inspectorDate = document.getElementById('inspector-date');
  const inspectorData = document.getElementById('inspector-data');
  const chartTooltip = document.getElementById('chart-tooltip');
  const chartXAxis = document.getElementById('chart-x-axis');
  const gridMaxLabel = document.getElementById('grid-max-label');
  const gridMidLabel = document.getElementById('grid-mid-label');

  // Discovery Controls DOM Elements
  const btnRefreshModels = document.getElementById('btn-refresh-models');
  const refreshModelsIcon = document.getElementById('refresh-models-icon');
  const modelsSourceBadge = document.getElementById('models-source-badge');

  // =========================================================================
  // Formatting & Utility Helpers
  // =========================================================================

  function escapeHtml(str) {
    if (str === null || str === undefined) return '';
    return String(str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#039;');
  }

  function redactEmails(text) {
    if (!text) return '';
    return String(text).replace(EMAIL_REGEX, '[redacted@email.com]');
  }

  function formatLogMessage(text) {
    if (!text) return '';
    const escaped = escapeHtml(text);
    return escaped.replace(EMAIL_REGEX, match => `<span class="blurred-email">${match}</span>`);
  }

  function updatePrivacyUI() {
    const btn = document.getElementById('btn-privacy');
    const textEl = document.getElementById('privacy-btn-text');
    const iconPath = document.getElementById('privacy-icon-path');

    if (isPrivacyMode) {
      document.body.classList.add('privacy-mode');
      if (btn) {
        btn.classList.add('btn-privacy-active');
        btn.setAttribute('aria-pressed', 'true');
        btn.title = 'Privacy Mode Active (Press P to toggle)';
      }
      if (textEl) textEl.textContent = 'Privacy: ON';
      if (iconPath) {
        iconPath.setAttribute('d', 'M13.875 18.825A10.05 10.05 0 0112 19c-4.478 0-8.268-2.943-9.543-7a9.97 9.97 0 011.563-3.029m5.858.908a3 3 0 114.243 4.243M9.878 9.878l4.242 4.242M9.88 9.88l-3.29-3.29m7.532 7.532l3.29 3.29M3 3l18 18');
      }
    } else {
      document.body.classList.remove('privacy-mode');
      if (btn) {
        btn.classList.remove('btn-privacy-active');
        btn.setAttribute('aria-pressed', 'false');
        btn.title = 'Toggle Privacy Mode (Press P)';
      }
      if (textEl) textEl.textContent = 'Privacy';
      if (iconPath) {
        iconPath.setAttribute('d', 'M15 12a3 3 0 11-6 0 3 3 0 016 0z M2.458 12C3.732 7.943 7.523 5 12 5c4.478 0 8.268 2.943 9.542 7-1.274 4.057-5.064 7-9.542 7-4.477 0-8.268-2.943-9.542-7z');
      }
    }
    renderCategoryRouteChips();

    // Refresh active route email title tooltip
    const activeEmailEl = document.getElementById('active-email');
    if (activeEmailEl && activeEmailEl.getAttribute('data-real-email')) {
      const realEmail = activeEmailEl.getAttribute('data-real-email');
      activeEmailEl.title = isPrivacyMode ? '[Protected in Privacy Mode]' : `${realEmail} (Click to copy)`;
    }

    // Re-render accounts grid if accounts data loaded
    if (rawAccountsData && rawAccountsData.length > 0) {
      renderAccountsGrid();
    }
    if (lastPlanValueReport) {
      renderPlanValueReport(lastPlanValueReport);
    }

    // Reapply log filtering to refresh blurred spans
    reapplyLogFilter();
  }

  function togglePrivacyMode() {
    isPrivacyMode = !isPrivacyMode;
    try {
      localStorage.setItem(PRIVACY_STORAGE_KEY, isPrivacyMode ? 'true' : 'false');
    } catch (_) {}
    updatePrivacyUI();
    showToast(isPrivacyMode ? 'Privacy Mode enabled (emails blurred for screenshots)' : 'Privacy Mode disabled', 'info', 2500);
  }

  function formatNumber(num) {
    if (num === null || num === undefined || isNaN(num)) return '0';
    return Number(num).toLocaleString('en-US');
  }

  function formatCompactNumber(num) {
    if (!num || isNaN(num)) return '0';
    const n = Number(num);
    if (n >= 1e9) return (n / 1e9).toFixed(1).replace(/\.0$/, '') + 'B';
    if (n >= 1e6) return (n / 1e6).toFixed(1).replace(/\.0$/, '') + 'M';
    if (n >= 1e3) return (n / 1e3).toFixed(1).replace(/\.0$/, '') + 'K';
    return n.toLocaleString('en-US');
  }

  function formatTimeOnly(isoStr) {
    if (!isoStr) return '--:--:--';
    const d = new Date(isoStr);
    if (isNaN(d.getTime())) return '--:--:--';
    return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  }

  function formatDateLabel(isoDateStr) {
    if (!isoDateStr) return '--';
    const parts = isoDateStr.split('-');
    if (parts.length === 3) {
      const d = new Date(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]));
      return d.toLocaleDateString([], { month: 'short', day: 'numeric' });
    }
    return isoDateStr;
  }

  function getLocalDateStr(d = new Date()) {
    const year = d.getFullYear();
    const month = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    return `${year}-${month}-${day}`;
  }

  function getClientTimezoneInfo() {
    let tz = '';
    try {
      tz = Intl.DateTimeFormat().resolvedOptions().timeZone || '';
    } catch (_) {
      tz = '';
    }
    const offsetMinutes = -new Date().getTimezoneOffset();
    return { tz, offsetMinutes };
  }

  // Calculate live countdown timer from reset time string
  function getRemainingSeconds(resetTimeStr) {
    if (!resetTimeStr) return 0;
    const target = new Date(resetTimeStr).getTime();
    if (isNaN(target) || target <= 0) return 0;
    const diff = Math.floor((target - Date.now()) / 1000);
    return Math.max(0, diff);
  }

  function formatRemainingDuration(totalSeconds) {
    if (totalSeconds <= 0) return 'Reset ready';
    const d = Math.floor(totalSeconds / 86400);
    const h = Math.floor((totalSeconds % 86400) / 3600);
    const m = Math.floor((totalSeconds % 3600) / 60);
    const s = totalSeconds % 60;

    if (d > 0) return `${d}d ${h}h ${m}m`;
    if (h > 0) return `${h}h ${m}m ${s}s`;
    if (m > 0) return `${m}m ${s}s`;
    return `${s}s`;
  }

  function formatRefreshDuration(totalSeconds) {
    if (totalSeconds <= 0) return 'Quota available';
    const d = Math.floor(totalSeconds / 86400);
    const h = Math.floor((totalSeconds % 86400) / 3600);
    const m = Math.floor((totalSeconds % 3600) / 60);
    const s = totalSeconds % 60;

    if (d > 0) return `${d}d ${h}h ${m}m`;
    if (h > 0) return `${h}h ${m}m`;
    if (m > 0) return `${m}m ${s}s`;
    return `${s}s`;
  }

  // =========================================================================
  // Non-Blocking Toast Notification System
  // =========================================================================

  function showToast(message, type = 'info', duration = 4000) {
    if (!toastContainer) return;

    const toast = document.createElement('div');
    toast.className = `toast toast-${type}`;
    toast.setAttribute('role', 'alert');

    toast.innerHTML = `
      <div class="toast-message">${escapeHtml(message)}</div>
      <button class="toast-close" aria-label="Dismiss notification">&times;</button>
    `;

    const closeBtn = toast.querySelector('.toast-close');
    const dismiss = () => {
      toast.style.opacity = '0';
      toast.style.transform = 'translateY(6px)';
      setTimeout(() => {
        if (toast.parentNode) toast.parentNode.removeChild(toast);
      }, 150);
    };

    closeBtn.addEventListener('click', dismiss);
    toastContainer.appendChild(toast);

    if (duration > 0) {
      setTimeout(dismiss, duration);
    }
  }

  async function copyToClipboard(text, label = 'Content') {
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
        showToast(`${label} copied to clipboard`, 'success', 2500);
      } else {
        const textarea = document.createElement('textarea');
        textarea.value = text;
        textarea.style.position = 'fixed';
        textarea.style.opacity = '0';
        document.body.appendChild(textarea);
        textarea.select();
        document.execCommand('copy');
        document.body.removeChild(textarea);
        showToast(`${label} copied to clipboard`, 'success', 2500);
      }
    } catch (e) {
      showToast(`Failed to copy to clipboard: ${e.message}`, 'error', 3000);
    }
  }

  // =========================================================================
  // Status & Active Account Management
  // =========================================================================

  async function fetchStatus() {
    try {
      const res = await fetch('/api/status');
      if (!res.ok) return;
      const data = await res.json();

      // Version badge
      const versionEl = document.getElementById('switcher-version');
      if (versionEl && data.version) {
        versionEl.textContent = data.version.startsWith('v') ? data.version : `v${data.version}`;
      }

      // Active Account Route
      const activeEmailEl = document.getElementById('active-email');
      const activeDetailsEl = document.getElementById('active-details');
      const activeBadge = document.getElementById('active-status-badge');
      const copyActiveBtn = document.getElementById('btn-copy-active-email');

      if (data.active_account) {
        const email = data.active_account.email;
        activeEmailEl.textContent = email;
        activeEmailEl.setAttribute('data-real-email', email);
        activeEmailEl.title = isPrivacyMode ? '[Protected in Privacy Mode]' : `${email} (Click to copy)`;
        activeEmailEl.style.cursor = isPrivacyMode ? 'default' : 'pointer';
        activeEmailEl.onclick = () => {
          const toCopy = isPrivacyMode ? '[redacted@email.com]' : email;
          copyToClipboard(toCopy, isPrivacyMode ? 'Redacted email' : 'Account email');
        };

        if (copyActiveBtn) {
          copyActiveBtn.style.display = 'inline-flex';
          copyActiveBtn.title = isPrivacyMode ? 'Copy redacted email' : 'Copy active email';
          copyActiveBtn.onclick = () => {
            const toCopy = isPrivacyMode ? '[redacted@email.com]' : email;
            copyToClipboard(toCopy, isPrivacyMode ? 'Redacted email' : 'Account email');
          };
        }

        let createdDateStr = 'recent';
        if (data.active_account.created_at) {
          const d = new Date(data.active_account.created_at);
          if (!isNaN(d.getTime())) {
            createdDateStr = d.toLocaleDateString();
          }
        }
        activeDetailsEl.textContent = `ID: ${data.active_account.id.slice(0, 8)}... • Added ${createdDateStr} • HTTP 429 auto-failover armed`;

        const isExhausted = data.active_account.status === 'exhausted';
        activeBadge.textContent = (data.active_account.status || 'ACTIVE').toUpperCase();
        activeBadge.className = isExhausted ? 'badge badge-danger' : 'badge badge-success';
      } else {
        activeEmailEl.removeAttribute('data-real-email');
        activeEmailEl.textContent = 'No Active Google Account';
        activeEmailEl.title = 'No account selected';
        activeEmailEl.style.cursor = 'default';
        activeEmailEl.onclick = null;
        if (copyActiveBtn) copyActiveBtn.style.display = 'none';

        activeDetailsEl.textContent = 'Authenticate an account or select one below to arm proxy';
        activeBadge.textContent = 'STANDBY';
        activeBadge.className = 'badge badge-warning';
      }

      // Quick Stats
      const accountsCountStat = document.getElementById('accounts-stat-count');
      const accountsSubtext = document.getElementById('accounts-stat-subtext');
      if (accountsCountStat) {
        accountsCountStat.textContent = data.total_accounts || 0;
      }
      if (accountsSubtext) {
        const standby = Math.max(0, (data.total_accounts || 0) - (data.active_account ? 1 : 0));
        accountsSubtext.textContent = standby > 0 ? `${standby} standby failover target${standby === 1 ? '' : 's'}` : 'Single account routing';
      }

      if (data.category_modes) {
        rawCategoryModes = Object.assign({}, rawCategoryModes, data.category_modes);
      }
    } catch (e) {
      console.warn('Failed to fetch status:', e);
    }
  }

  // =========================================================================
  // Accounts Pool & Live Quota Matrix
  // =========================================================================

  async function fetchAccounts() {
    try {
      const res = await fetch('/api/accounts');
      if (!res.ok) return;
      const accounts = await res.json();
      rawAccountsData = Array.isArray(accounts) ? accounts : [];

      if (rawAccountsData.length > 0 && rawAccountsData[0].category_modes) {
        rawCategoryModes = Object.assign({}, rawCategoryModes, rawAccountsData[0].category_modes);
      }

      const countBadge = document.getElementById('accounts-count-badge');
      if (countBadge) {
        countBadge.textContent = `${rawAccountsData.length} account${rawAccountsData.length === 1 ? '' : 's'}`;
      }

      renderAccountsGrid();
      renderCategoryRouteChips();
      updateLastPollTime();
    } catch (e) {
      console.warn('Failed to fetch accounts:', e);
    }
  }

  function normalizeModelId(id) {
    return String(id || '').trim().toLowerCase().replace(/^models\//, '');
  }

  function parseModelTierInfo(r) {
    if (!r) return { baseName: '', tier: '' };
    const rawMid = (r.model_id || '').trim();
    let dName = (r.display_name || rawMid).trim();
    let baseName = dName;
    let tier = '';

    // 1. If dName is raw slug like "gemini-3.8-flash-tiered", humanize baseName & extract tier
    if (/^[a-z0-9_.-]+$/.test(dName) && dName.includes('-')) {
      const parts = dName.split('-');
      const lastPart = parts[parts.length - 1].toLowerCase();
      if (['xhigh', 'high', 'medium', 'med', 'low', 'minimal', 'min', 'thinking', 'think', 'preview', 'tiered', 'image'].includes(lastPart)) {
        tier = lastPart === 'xhigh' ? 'XHigh' : (lastPart === 'minimal' || lastPart === 'min' ? 'Min' : lastPart.charAt(0).toUpperCase() + lastPart.slice(1));
        parts.pop();
      }
      baseName = parts.map(p => {
        const pl = p.toLowerCase();
        if (pl === 'gemini') return 'Gemini';
        if (pl === 'claude') return 'Claude';
        if (pl === 'gpt') return 'GPT';
        if (pl === 'pro') return 'Pro';
        if (pl === 'flash') return 'Flash';
        if (pl === 'lite') return 'Lite';
        if (pl === 'argon') return 'Argon';
        return p.charAt(0).toUpperCase() + p.slice(1);
      }).join(' ');
    }

    // 2. Strip trailing disambiguated model-ID slug like (gemini-2.5-flash-lite) independently first
    const disambigMatch = baseName.match(/\s*\(([a-z0-9._-]+-[a-z0-9._-]+)\)$/);
    if (disambigMatch) {
      const innerSlug = disambigMatch[1].toLowerCase();
      if (innerSlug.includes('xhigh') && innerSlug.includes('tiered')) tier = 'XHigh Tiered';
      else if (innerSlug.includes('high') && innerSlug.includes('tiered')) tier = 'High Tiered';
      else if (innerSlug.includes('xhigh')) tier = 'XHigh';
      else if (innerSlug.includes('high')) tier = 'High';
      else if (innerSlug.includes('medium') || innerSlug.endsWith('-med')) tier = 'Med';
      else if (innerSlug.includes('low')) tier = 'Low';
      else if (innerSlug.includes('minimal') || innerSlug.endsWith('-min')) tier = 'Min';
      else if (innerSlug.includes('thinking') || innerSlug.includes('think')) tier = 'Think';
      else if (innerSlug.includes('preview')) tier = 'Preview';
      else if (innerSlug.includes('tiered')) tier = 'Tiered';
      else if (innerSlug.includes('image')) tier = 'Image';
      else if (innerSlug.endsWith('-lite')) tier = 'Lite';
      else tier = 'Std';
      baseName = baseName.replace(/\s*\([a-z0-9_.-]+\)$/i, '').trim();
    }

    // 3. Iteratively strip single- or multi-word parenthesized variant tags, e.g. (High), (High Tiered), (XHigh Tiered)
    const variantRe = /\s*\(((?:XHigh|High|Medium|Med|Low|Minimal|Min|Thinking|Think|Preview|Tiered|Image)(?:\s+(?:XHigh|High|Medium|Med|Low|Minimal|Min|Thinking|Think|Preview|Tiered|Image))*)\)$/i;
    let variantMatch;
    let variantTier = '';
    while ((variantMatch = baseName.match(variantRe)) !== null) {
      const normalized = variantMatch[1]
        .trim()
        .split(/\s+/)
        .map(w => {
          const wl = w.toLowerCase();
          if (wl === 'xhigh') return 'XHigh';
          if (wl === 'minimal' || wl === 'min') return 'Min';
          if (wl === 'medium' || wl === 'med') return 'Med';
          if (wl === 'thinking' || wl === 'think') return 'Think';
          return wl.charAt(0).toUpperCase() + wl.slice(1);
        })
        .join(' ');
      if (!variantTier) variantTier = normalized;
      baseName = baseName.replace(variantRe, '').trim();
    }
    if (variantTier) {
      tier = variantTier;
    }

    // 4. Fallback: inspect model_id suffix if tier is still empty
    if (!tier) {
      const mid = rawMid.toLowerCase();
      if (mid.endsWith('-xhigh-tiered')) tier = 'XHigh Tiered';
      else if (mid.endsWith('-high-tiered')) tier = 'High Tiered';
      else if (mid.endsWith('-xhigh')) tier = 'XHigh';
      else if (mid.endsWith('-high')) tier = 'High';
      else if (mid.endsWith('-medium') || mid.endsWith('-med')) tier = 'Med';
      else if (mid.endsWith('-low')) tier = 'Low';
      else if (mid.endsWith('-minimal') || mid.endsWith('-min')) tier = 'Min';
      else if (mid.endsWith('-thinking') || mid.endsWith('-think')) tier = 'Think';
      else if (mid.endsWith('-preview')) tier = 'Preview';
      else if (mid.endsWith('-tiered')) tier = 'Tiered';
    }

    return { baseName, tier };
  }

  function getVisibleAccountModelRules(acc) {
    const allRules = (acc && acc.model_rules) || [];
    const hasDiscovered = allRules.some(r => r && r.discovered === true);
    if (!hasDiscovered) return allRules;
    return allRules.filter(r => r && r.discovered !== false);
  }

  function isNonRoutableInternalModel(modelId) {
    const mid = (modelId || '').toLowerCase();
    return mid.startsWith('tab_') || mid.startsWith('chat_');
  }

  function classifyAccountRules(acc) {
    const rules = getVisibleAccountModelRules(acc);
    const primaryRules = { claude: [], gemini: [] };
    const legacyRules = { claude: [], gemini: [] };
    const primaryBases = { claude: new Set(), gemini: new Set() };
    const hasPickerMetadata = rules.some(r => r && r.in_picker === true);

    const routable = [];
    rules.forEach(r => {
      const bucket = getModelRuleBucket(r);
      if (!bucket || !primaryRules[bucket]) return;
      const mid = (r.model_id || r.id || '').toLowerCase();
      if (isNonRoutableInternalModel(mid)) return;
      const { baseName } = parseModelTierInfo(r);
      const baseKey = (baseName || mid).toLowerCase();
      routable.push({ r, bucket, mid, baseKey });
      if (!isInternalOrPreviewModel(mid) && (!hasPickerMetadata || r.in_picker === true)) {
        primaryBases[bucket].add(baseKey);
      }
    });

    routable.forEach(({ r, bucket, baseKey }) => {
      if (primaryBases[bucket].has(baseKey)) {
        primaryRules[bucket].push(r);
      } else {
        legacyRules[bucket].push(r);
      }
    });

    return { rules, primaryRules, legacyRules };
  }

  function countAccountPinnedGroups(acc) {
    if (!acc || !Array.isArray(acc.active_models) || acc.active_models.length === 0) return 0;
    const activeSet = new Set(acc.active_models.map(normalizeModelId));
    const { rules, primaryRules, legacyRules } = classifyAccountRules(acc);
    if (rules.length === 0) return acc.active_models.length;
    const pinnedBases = new Set();
    [...primaryRules.claude, ...primaryRules.gemini, ...legacyRules.claude, ...legacyRules.gemini].forEach(r => {
      if (activeSet.has(normalizeModelId(r.model_id))) {
        const { baseName } = parseModelTierInfo(r);
        pinnedBases.add((baseName || r.model_id || '').toLowerCase());
      }
    });
    return pinnedBases.size;
  }

  function updateAccountPoolSubtext() {
    const accountsSubtext = document.getElementById('accounts-stat-subtext');
    if (!accountsSubtext || !Array.isArray(rawAccountsData) || rawAccountsData.length === 0) return;
    const healthy = rawAccountsData.filter(a => a.status !== 'disabled' && a.status !== 'error');
    const routingCount = healthy.filter(a => (Array.isArray(a.active_categories) && a.active_categories.length > 0) || countAccountPinnedGroups(a) > 0).length;
    const standby = Math.max(0, healthy.length - routingCount);
    if (healthy.length <= 1) {
      accountsSubtext.textContent = 'Single account routing';
    } else if (standby > 0) {
      accountsSubtext.textContent = `${routingCount} active • ${standby} standby failover target${standby === 1 ? '' : 's'}`;
    } else {
      accountsSubtext.textContent = `${routingCount} active routing`;
    }
  }

  function computeExclusiveModelMap() {
    const enabledAccounts = (rawAccountsData || []).filter(a => a.status !== 'disabled');
    if (enabledAccounts.length < 2) {
      return { modelProviders: new Map(), baseNameProviders: new Map() };
    }

    const modelProviders = new Map(); // model_id -> Set(account_id)
    const baseNameProviders = new Map(); // baseName.toLowerCase() -> Set(account_id)

    enabledAccounts.forEach(acc => {
      const disabledCats = acc.disabled_categories || [];
      const { primaryRules } = classifyAccountRules(acc);
      [...primaryRules.claude, ...primaryRules.gemini].forEach(r => {
        if (r.enabled === false) return;
        const mid = (r.model_id || '').trim();
        const g = getModelRuleBucket(r);
        if (!g) return;
        const catMap = { claude: 'claude_gpt', gemini: 'gemini' };
        const catKey = catMap[g] || g;
        if (catKey && disabledCats.includes(catKey)) return;

        const { baseName } = parseModelTierInfo(r);

        if (mid) {
          if (!modelProviders.has(mid)) modelProviders.set(mid, new Set());
          modelProviders.get(mid).add(acc.id);
        }

        if (baseName) {
          const lowerBase = baseName.toLowerCase();
          if (!baseNameProviders.has(lowerBase)) baseNameProviders.set(lowerBase, new Set());
          baseNameProviders.get(lowerBase).add(acc.id);
        }
      });
    });

    return { modelProviders, baseNameProviders };
  }

  function renderAccountsGrid() {
    if (!accountsGrid) return;
    accountsGrid.innerHTML = '';

    if (rawAccountsData.length === 0) {
      accountsGrid.innerHTML = `
        <div class="empty-state" style="grid-column: 1 / -1;">
          <div class="empty-state-title">No Google Accounts in Pool</div>
          <div class="empty-state-subtext">
            Authenticate your first Google account with 1-Click OAuth to start proxying Google Antigravity 2.0 requests with zero-latency failover.
          </div>
          <button class="btn btn-primary btn-add-first-account" style="margin-top: 0.5rem;">
            Authenticate Account Now
          </button>
        </div>
      `;

      const addFirstBtn = accountsGrid.querySelector('.btn-add-first-account');
      if (addFirstBtn) {
        addFirstBtn.addEventListener('click', handleAddAccount);
      }
      return;
    }

    const exclusiveMap = computeExclusiveModelMap();

    rawAccountsData.forEach(acc => {
      const card = createAccountCard(acc, exclusiveMap);
      accountsGrid.appendChild(card);
    });

    updateAccountPoolSubtext();
    requestAnimationFrame(() => drawPoolCircuits());
  }

  function drawPoolCircuits() {
    if (!accountsGrid || rawAccountsData.length < 2) {
      const existing = document.getElementById('pool-circuit-canvas');
      if (existing) existing.remove();
      return;
    }

    let svg = document.getElementById('pool-circuit-canvas');
    if (!svg) {
      svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
      svg.id = 'pool-circuit-canvas';
      svg.setAttribute('class', 'pool-circuit-canvas');
      accountsGrid.appendChild(svg);
    }
    svg.innerHTML = '';

    const gridRect = accountsGrid.getBoundingClientRect();
    if (gridRect.width === 0 || gridRect.height === 0) return;

    svg.setAttribute('viewBox', `0 0 ${gridRect.width} ${gridRect.height}`);

    const categories = ['claude_gpt', 'gemini'];

    categories.forEach(catKey => {
      const activeEl = accountsGrid.querySelector(`.quota-group.bucket-active-pool[data-category-group="${catKey}"]`);
      const standbyEls = Array.from(accountsGrid.querySelectorAll(`.quota-group.bucket-standby-pool[data-category-group="${catKey}"]`));

      if (!activeEl || standbyEls.length === 0) return;

      const sequence = [activeEl, ...standbyEls];

      for (let i = 0; i < sequence.length - 1; i++) {
        const fromEl = sequence[i];
        const toEl = sequence[i + 1];

        const r1 = fromEl.getBoundingClientRect();
        const r2 = toEl.getBoundingClientRect();

        const h1 = fromEl.querySelector('.quota-group-header');
        const h2 = toEl.querySelector('.quota-group-header');
        const r1H = h1 ? h1.getBoundingClientRect() : r1;
        const r2H = h2 ? h2.getBoundingClientRect() : r2;

        let x1, y1, x2, y2;

        if (r1.left < r2.left) {
          x1 = r1.right - gridRect.left;
          y1 = (r1H.top + r1H.bottom) / 2 - gridRect.top;
          x2 = r2.left - gridRect.left;
          y2 = (r2H.top + r2H.bottom) / 2 - gridRect.top;
        } else if (r1.left > r2.left) {
          x1 = r1.left - gridRect.left;
          y1 = (r1H.top + r1H.bottom) / 2 - gridRect.top;
          x2 = r2.right - gridRect.left;
          y2 = (r2H.top + r2H.bottom) / 2 - gridRect.top;
        } else {
          x1 = (r1.left + r1.right) / 2 - gridRect.left;
          y1 = r1.bottom - gridRect.top;
          x2 = (r2.left + r2.right) / 2 - gridRect.left;
          y2 = r2.top - gridRect.top;
        }

        const dx = Math.abs(x2 - x1) * 0.5;
        let d = '';

        if (Math.abs(r1.left - r2.left) < 10) {
          d = `M ${x1} ${y1} C ${x1} ${y1 + 15}, ${x2} ${y2 - 15}, ${x2} ${y2}`;
        } else {
          const cx1 = x1 + (x2 > x1 ? dx : -dx);
          const cx2 = x2 - (x2 > x1 ? dx : -dx);
          d = `M ${x1} ${y1} C ${cx1} ${y1}, ${cx2} ${y2}, ${x2} ${y2}`;
        }

        const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
        path.setAttribute('class', 'circuit-path');
        path.setAttribute('data-category', catKey);
        path.setAttribute('d', d);
        svg.appendChild(path);

        const dot1 = document.createElementNS('http://www.w3.org/2000/svg', 'circle');
        dot1.setAttribute('class', 'circuit-dot origin-dot');
        dot1.setAttribute('data-category', catKey);
        dot1.setAttribute('cx', x1);
        dot1.setAttribute('cy', y1);
        dot1.setAttribute('r', '2.5');
        svg.appendChild(dot1);

        const dot2 = document.createElementNS('http://www.w3.org/2000/svg', 'circle');
        dot2.setAttribute('class', 'circuit-dot target-dot');
        dot2.setAttribute('data-category', catKey);
        dot2.setAttribute('cx', x2);
        dot2.setAttribute('cy', y2);
        dot2.setAttribute('r', '2.5');
        svg.appendChild(dot2);
      }
    });
  }

  function createAccountCard(acc, exclusiveMap) {
    const card = document.createElement('div');
    const isActive = Boolean(acc.is_active);
    const isExhausted = acc.status === 'exhausted';

    card.className = `account-card ${isActive ? 'is-active' : ''}`;
    card.setAttribute('data-account-id', acc.id);

    const buckets = acc.buckets || [];

    function findBucket(windowPattern, namePattern, excludePattern) {
      return buckets.find(b => {
        const idOrName = ((b.bucket_id || '') + ' ' + (b.display_name || '')).toLowerCase();
        const windowMatch = (b.window || '').toLowerCase().includes(windowPattern.toLowerCase());
        const nameMatch = idOrName.includes(namePattern.toLowerCase()) &&
          !(excludePattern && idOrName.includes(excludePattern.toLowerCase()));
        return windowMatch && nameMatch;
      }) || null;
    }

    const claude5h = findBucket('5h', '3p') || findBucket('5h', 'claude');
    const claudeWeekly = findBucket('weekly', '3p') || findBucket('weekly', 'claude');
    const gemini5h = findBucket('5h', 'gemini');
    const geminiWeekly = findBucket('weekly', 'gemini');

    // Identify standard buckets to find any custom/other buckets
    const standardBucketSet = new Set([claude5h, claudeWeekly, gemini5h, geminiWeekly].filter(Boolean));
    const extraBuckets = buckets.filter(b => !standardBucketSet.has(b));

    function isBucketDepleted(bucket) {
      if (!bucket) return false;
      const fraction = Math.max(0, Math.min(1, bucket.remaining_fraction ?? 1.0));
      const pct = Math.round(fraction * 100);
      if (pct > 0) return false;
      if (bucket.reset_time) {
        const remainingSec = getRemainingSeconds(bucket.reset_time);
        return remainingSec > 0;
      }
      return true;
    }

    function renderQuotaRow(label, bucket) {
      if (!bucket) {
        return `
          <div class="quota-row">
            <div class="quota-labels">
              <span class="quota-name">${escapeHtml(label)}</span>
              <span class="quota-pct text-muted tabular-nums">--%</span>
            </div>
            <div class="quota-bar-track">
              <div class="quota-bar-fill bar-healthy" style="width: 100%; opacity: 0.15;"></div>
            </div>
          </div>
        `;
      }

      const fraction = Math.max(0, Math.min(1, bucket.remaining_fraction ?? 1.0));
      const pct = Math.round(fraction * 100);
      const isDepleted = pct === 0;

      let barClass = 'bar-healthy';
      let textClass = 'text-success';
      if (pct <= 20) {
        barClass = 'bar-danger';
        textClass = 'text-danger';
      } else if (pct <= 50) {
        barClass = 'bar-warning';
        textClass = 'text-warning';
      }

      let statusHtml = '';
      if (isDepleted && bucket.reset_time) {
        const remainingSec = getRemainingSeconds(bucket.reset_time);
        const cooldownStr = formatRemainingDuration(remainingSec);
        const isReady = remainingSec <= 0;
        statusHtml = `
          <div class="cooldown-alert" data-reset-time="${escapeHtml(bucket.reset_time)}" style="${isReady ? 'color: var(--color-success);' : ''}">
            <span class="cooldown-dot ${isReady ? 'ready' : ''}"></span>
            <span>Cooldown: <span class="cooldown-timer tabular-nums">${escapeHtml(cooldownStr)}</span></span>
          </div>
        `;
      } else if (pct < 100 && bucket.reset_time) {
        const remainingSec = getRemainingSeconds(bucket.reset_time);
        if (remainingSec > 0) {
          const refreshStr = formatRefreshDuration(remainingSec);
          statusHtml = `
            <div class="quota-refresh-status ${textClass}" data-reset-time="${escapeHtml(bucket.reset_time)}">
              <span>Refreshes in <span class="quota-refresh-timer tabular-nums">${escapeHtml(refreshStr)}</span></span>
            </div>
          `;
        } else {
          if (pct < 100) {
            statusHtml = `
              <div class="quota-refresh-status text-success quota-status-available">
                <span>Quota available</span>
              </div>
            `;
          }
        }
      } else if (pct < 100) {
        statusHtml = `
          <div class="quota-refresh-status text-success quota-status-available">
            <span>Quota available</span>
          </div>
        `;
      }

      return `
        <div class="quota-row">
          <div class="quota-labels">
            <span class="quota-name">${escapeHtml(label)}</span>
            <span class="quota-pct ${textClass} tabular-nums">${pct}%</span>
          </div>
          <div class="quota-bar-track">
            <div class="quota-bar-fill ${barClass}" style="width: ${pct}%;"></div>
          </div>
          ${statusHtml}
        </div>
      `;
    }

    // Per-category interactive routing state (Bucket Borders & In-Header Controls)
    const activeCats = acc.active_categories || [];
    const disabledCats = acc.disabled_categories || [];

    // Model rules categorized by bucket (grouped by baseName before primary/legacy split)
    const { rules, primaryRules, legacyRules } = classifyAccountRules(acc);

    function formatTierLabel(tier) {
      const t = tier.toLowerCase();
      if (t === 'xhigh') return 'XHigh';
      if (t === 'xhigh tiered') return 'XHigh Tiered';
      if (t === 'high tiered') return 'High Tiered';
      if (t === 'minimal' || t === 'min') return 'Min';
      if (t === 'medium' || t === 'med') return 'Med';
      if (t === 'thinking' || t === 'think') return 'Think';
      return tier;
    }

    const isClaudeExhausted = isBucketDepleted(claude5h) || isBucketDepleted(claudeWeekly);
    const isGeminiExhausted = isBucketDepleted(gemini5h) || isBucketDepleted(geminiWeekly);

    function getCategoryRouting(catKey, catLabel, isExhausted, isUnentitled) {
      if (isUnentitled) {
        return {
          groupClass: 'bucket-unentitled',
          pillHtml: `<span class="category-unentitled-pill" title="No ${escapeHtml(catLabel)} models or quota detected on this account">Not Entitled</span>`,
          isInPool: false
        };
      }
      const isPinned = activeCats.includes(catKey);
      const isDisabled = disabledCats.includes(catKey);
      const catMode = (acc.category_modes && acc.category_modes[catKey]) || rawCategoryModes[catKey] || 'pool';

      let pillClass = '';
      let groupClass = '';
      let actionIcon = '';
      let actionTitle = '';
      let nextMode = '';
      let nextEnabled = false;
      let isInPool = false;

      if (isPinned) {
        if (catMode === 'solo') {
          pillClass = 'state-active-solo';
          groupClass = 'bucket-active-solo';
          actionIcon = '🔒';
          actionTitle = 'Solo Mode active (rotation blocked). Click to switch to Pool';
          nextMode = 'pool';
          isInPool = false;
        } else {
          pillClass = 'state-active-pool';
          groupClass = 'bucket-active-pool';
          actionIcon = '🔄';
          actionTitle = 'Pool Mode active (auto-rotates). Click to switch to Solo';
          nextMode = 'solo';
          isInPool = !isExhausted;
        }
      } else {
        if (isDisabled) {
          pillClass = 'state-excluded';
          groupClass = 'bucket-excluded';
          actionIcon = '+';
          actionTitle = 'Excluded from category failover. Click to re-enable';
          nextEnabled = true;
          isInPool = false;
        } else if (isExhausted) {
          pillClass = 'state-standby-exhausted';
          groupClass = 'bucket-standby-pool';
          actionIcon = '⊘';
          actionTitle = 'Quota exhausted (in cooldown). Click to exclude from category failover';
          nextEnabled = false;
          isInPool = false;
        } else if (catMode === 'solo') {
          pillClass = 'state-standby-solo';
          groupClass = 'bucket-standby-solo';
          actionIcon = '🔒';
          actionTitle = 'Solo Mode active on serving account (rotation blocked). Click to switch to Pool';
          nextMode = 'pool';
          isInPool = false;
        } else {
          pillClass = 'state-standby';
          groupClass = 'bucket-standby-pool';
          actionIcon = '⊘';
          actionTitle = 'Standby failover target. Click to exclude from pool';
          nextEnabled = false;
          isInPool = true;
        }
      }

      if (isExhausted) {
        groupClass += ' bucket-exhausted';
      }

      const pillHtml = `
        <div class="category-pin-pill ${pillClass}">
          <button type="button" class="pill-label-zone"
                  data-id="${escapeHtml(acc.id)}"
                  data-category="${catKey}"
                  title="${isPinned ? `${catLabel} is currently serving traffic on this account` : `Click to activate ${catLabel} on this account`}"
                  aria-label="${isPinned ? `${catLabel} active on ${escapeHtml(acc.id.slice(0, 8))}` : `Activate ${catLabel} on ${escapeHtml(acc.id.slice(0, 8))}`}">
            <span class="pin-icon">${isPinned ? '●' : (isDisabled ? '🚫' : '○')}</span>
            <span class="pin-label">${isPinned ? 'Active' : 'Activate'}</span>
          </button>
          <button type="button" class="pill-action-zone"
                  data-id="${escapeHtml(acc.id)}"
                  data-category="${catKey}"
                  data-is-pinned="${isPinned ? 'true' : 'false'}"
                  data-next-mode="${nextMode}"
                  data-next-enabled="${nextEnabled ? 'true' : 'false'}"
                  title="${actionTitle}"
                  aria-label="${actionTitle}">
            <span class="action-icon">${actionIcon}</span>
          </button>
        </div>
      `;

      return { groupClass, pillHtml, isInPool };
    }

    function buildModelGroupRows(ruleList, groupKey) {
      if (!ruleList || ruleList.length === 0) return { count: 0, pinnedCount: 0, html: '' };
      const tierWeights = {
        'minimal': 0, 'min': 0,
        'low': 1,
        'medium': 2, 'med': 2,
        'std': 3,
        'lite': 4,
        'high': 5,
        'high tiered': 6,
        'xhigh': 7,
        'xhigh tiered': 8,
        'thinking': 9, 'think': 9,
        'preview': 10, 'tiered': 11, 'image': 12
      };
      const getTierWeight = (t) => {
        const key = (t || '').toLowerCase();
        return key in tierWeights ? tierWeights[key] : 99;
      };
      const baseModelMap = new Map();
      ruleList.forEach(r => {
        const { baseName, tier } = parseModelTierInfo(r);
        if (!baseModelMap.has(baseName)) {
          baseModelMap.set(baseName, { baseName, rules: [], tiers: [] });
        }
        const item = baseModelMap.get(baseName);
        item.rules.push(r);
        if (tier) {
          const existingTier = item.tiers.find(t => t.tier.toLowerCase() === tier.toLowerCase());
          if (!existingTier) {
            item.tiers.push({ tier, rules: [r] });
          } else {
            existingTier.rules.push(r);
          }
        }
      });

      baseModelMap.forEach(item => {
        item.tiers.sort((a, b) => getTierWeight(a.tier) - getTierWeight(b.tier));
      });

      const catMap = { claude: 'claude_gpt', gemini: 'gemini' };
      const catKey = catMap[groupKey] || groupKey;
      const isPinned = activeCats.includes(catKey);
      const activeModelSet = new Set((Array.isArray(acc.active_models) ? acc.active_models : []).map(normalizeModelId));
      let pinnedCount = 0;

      const rowsHtml = Array.from(baseModelMap.values()).map(item => {
        const modelIds = item.rules.map(r => r.model_id).join(',');

        const visibleTiers = item.tiers.filter(({ tier }) => !(item.rules.length === 1 && tier === 'Std'));
        let badgesHtml = '';
        if (visibleTiers.length > 0) {
          badgesHtml = `
            <div class="model-tier-badges">
              ${visibleTiers.map(({ tier, rules: tierRules }) => {
                const tooltipLines = Array.from(new Set((tierRules || []).map(tr => tr.display_name || tr.model_id).filter(Boolean)));
                return `
                <span class="model-tier-badge"
                      title="${escapeHtml(tooltipLines.join('\n'))}">
                  ${escapeHtml(formatTierLabel(tier))}
                </span>
              `;
              }).join('')}
            </div>
          `;
        }

        const lowerBase = (item.baseName || '').toLowerCase();
        const baseProviders = exclusiveMap?.baseNameProviders?.get(lowerBase);
        const isExclusiveBase = Boolean(baseProviders && baseProviders.size === 1 && baseProviders.has(acc.id));

        const isExclusiveRules = item.rules.length > 0 && item.rules.every(r => {
          const p = exclusiveMap?.modelProviders?.get(r.model_id);
          return p && p.size === 1 && p.has(acc.id);
        });

        const isExclusive = isExclusiveBase || isExclusiveRules;

        let exclusiveBadgeHtml = '';
        if (isExclusive) {
          const exclusiveTooltip = isPinned
            ? `Exclusive provider in pool: selecting ${item.baseName} in the IDE routes to this account.`
            : `Exclusive provider in pool: selecting ${item.baseName} in the IDE routes to this account automatically, even while in standby.`;
          exclusiveBadgeHtml = `
            <span class="model-pool-route-badge" title="${escapeHtml(exclusiveTooltip)}">
              Pool Route ⚡
            </span>
          `;
        }

        let fallbackHtml = '';
        const isFallbackActive = Boolean(currentAppConfig.fallback_secondary_enabled);
        const normPrimary = normalizeModelId(currentAppConfig.model_primary);
        const normSecondary = normalizeModelId(currentAppConfig.model_secondary);
        const isPrimary = isFallbackActive && normPrimary !== '' && item.rules.some(r => normalizeModelId(r.model_id) === normPrimary);
        const isSecondary = isFallbackActive && normSecondary !== '' && item.rules.some(r => normalizeModelId(r.model_id) === normSecondary);

        if (isPrimary) {
          const secModel = getCandidateModels().find(m => normalizeModelId(m.id) === normSecondary);
          const secName = secModel?.display_name || currentAppConfig.model_secondary;
          fallbackHtml = `
            <button type="button" class="model-fallback-btn is-active"
                    data-action="configure-fallback"
                    data-model-ids="${escapeHtml(modelIds)}"
                    data-base-name="${escapeHtml(item.baseName)}"
                    title="Active 429 Fallback: Retries on ${escapeHtml(secName)}">
              ↪ ${escapeHtml(secName)}
            </button>
          `;
        } else if (isSecondary) {
          fallbackHtml = `
            <span class="model-fallback-badge" title="Target fallback model when primary hits 429">
              fallback target
            </span>
          `;
        } else {
          fallbackHtml = `
            <button type="button" class="model-fallback-btn"
                    data-action="set-fallback"
                    data-model-ids="${escapeHtml(modelIds)}"
                    data-base-name="${escapeHtml(item.baseName)}"
                    title="Set 429 fallback for ${escapeHtml(item.baseName)}">
              ↪
            </button>
          `;
        }

        const isPinnedHere = item.rules.some(r => activeModelSet.has(normalizeModelId(r.model_id)));
        if (isPinnedHere) {
          pinnedCount++;
        }
        const pinnedOtherAcc = !isPinnedHere
          ? (rawAccountsData || []).find(other => {
              if (other.id === acc.id || !Array.isArray(other.active_models) || other.active_models.length === 0) return false;
              const otherSet = new Set(other.active_models.map(normalizeModelId));
              return item.rules.some(r => otherSet.has(normalizeModelId(r.model_id)));
            })
          : null;

        let pinBtnClass = 'model-pin-btn';
        let pinBtnText = '○ Priority';
        let pinBtnTitle = `Click to prioritize ${item.baseName} on this account`;
        if (isPinnedHere) {
          pinBtnClass += ' is-pinned';
          pinBtnText = '● Priority';
          pinBtnTitle = `Priority active: ${item.baseName} routes to this account first. Click to unpin and follow bucket.`;
        } else if (pinnedOtherAcc) {
          pinBtnClass += ' is-pinned-elsewhere';
          const otherEmail = isPrivacyMode ? 'another account' : (pinnedOtherAcc.email || 'another account');
          pinBtnTitle = `Prioritized on ${otherEmail}. Click to move ${item.baseName} priority to this account.`;
        }

        const pinBtnHtml = `
          <button type="button" class="${pinBtnClass}"
                  data-model-ids="${escapeHtml(modelIds)}"
                  data-base-name="${escapeHtml(item.baseName)}"
                  data-pinned="${isPinnedHere ? 'true' : 'false'}"
                  title="${escapeHtml(pinBtnTitle)}">
            ${pinBtnText}
          </button>
        `;

        return `
          <div class="model-rule-row${isPinnedHere ? ' is-model-pinned' : ''}" data-model-ids="${escapeHtml(modelIds)}" data-group="${groupKey}">
            <div class="model-rule-info" title="${escapeHtml(item.baseName + '\nModels: ' + modelIds)}">
              <span class="model-rule-bullet">▪</span>
              <span class="model-rule-name">${escapeHtml(item.baseName)}</span>
              ${badgesHtml}
              ${exclusiveBadgeHtml}
            </div>
            <div class="model-rule-actions">
              ${pinBtnHtml}
              ${fallbackHtml}
            </div>
          </div>
        `;
      }).join('');

      return { count: baseModelMap.size, pinnedCount, html: rowsHtml };
    }

    function renderBucketModels(groupKey, primaryList, legacyList) {
      const std = buildModelGroupRows(primaryList, groupKey);
      const leg = buildModelGroupRows(legacyList, groupKey);

      if (std.count === 0 && leg.count === 0) {
        return { count: 0, totalCount: 0, pinnedCount: 0, html: '' };
      }

      const primaryHtml = std.count > 0 ? `
          <div class="bucket-models-header">
            <span class="bucket-models-title">Models (${std.count})</span>
          </div>
          <div class="bucket-models-rows">
            ${std.html}
          </div>
      ` : '';

      const legacyPinnedPill = leg.pinnedCount > 0
        ? `<span class="internal-models-pinned-pill">● ${leg.pinnedCount} pinned</span>`
        : '';
      const legacyHtml = leg.count > 0 ? `
          <details class="internal-models-drawer">
            <summary class="internal-models-summary">Legacy / Background Models (${leg.count})${legacyPinnedPill}</summary>
            <div class="internal-models-rows">
              ${leg.html}
            </div>
          </details>
      ` : '';

      return {
        count: std.count,
        totalCount: std.count + leg.count,
        pinnedCount: std.pinnedCount + leg.pinnedCount,
        html: `
        <div class="bucket-models-section" data-group="${groupKey}">
          ${primaryHtml}
          ${legacyHtml}
        </div>
      `
      };
    }

    const claudeModels = renderBucketModels('claude', primaryRules.claude, legacyRules.claude);
    const geminiModels = renderBucketModels('gemini', primaryRules.gemini, legacyRules.gemini);

    const allAccountRules = acc.model_rules || [];
    const hasDiscoveredCatalog = allAccountRules.some(r => r && r.discovered === true);
    const hasClaudeBuckets = Boolean(claude5h || claudeWeekly);
    const hasGeminiBuckets = Boolean(gemini5h || geminiWeekly);
    const isClaudeUnentitled = hasDiscoveredCatalog && !hasClaudeBuckets && claudeModels.totalCount === 0 && !activeCats.includes('claude_gpt');
    const isGeminiUnentitled = hasDiscoveredCatalog && !hasGeminiBuckets && geminiModels.totalCount === 0 && !activeCats.includes('gemini');

    const claudeRouting = getCategoryRouting('claude_gpt', 'Claude/GPT', isClaudeExhausted, isClaudeUnentitled);
    const geminiRouting = getCategoryRouting('gemini', 'Gemini', isGeminiExhausted, isGeminiUnentitled);

    // Build Model Groups with Bucket-Level Borders
    let extraHtml = '';
    if (extraBuckets.length > 0) {
      extraHtml = `
        <div class="quota-group">
          <div class="quota-group-header">
            <span class="quota-group-name">Additional Quota Limits</span>
          </div>
          ${extraBuckets.map(b => renderQuotaRow(b.display_name || b.bucket_id, b)).join('')}
        </div>
      `;
    }

    const quotaBodyHtml = `
      <!-- Group 1: Claude & GPT Models (3P) -->
      <div class="quota-group ${claudeRouting.groupClass}" data-category-group="claude_gpt" data-in-pool="${claudeRouting.isInPool ? 'true' : 'false'}">
        <div class="quota-group-header">
          <span class="quota-group-name">Claude & GPT Models</span>
          ${claudeRouting.pillHtml}
        </div>
        ${renderQuotaRow('5-Hour Sliding Limit', claude5h)}
        ${renderQuotaRow('Weekly Sliding Limit', claudeWeekly)}
        ${claudeModels.html || (isClaudeUnentitled ? '<div class="category-unentitled-empty">No Claude &amp; GPT entitlement on this account</div>' : '')}
      </div>

      <div class="quota-slot-tail">
        <!-- Group 2: Gemini Models -->
        <div class="quota-group ${geminiRouting.groupClass}" data-category-group="gemini" data-in-pool="${geminiRouting.isInPool ? 'true' : 'false'}">
          <div class="quota-group-header">
            <span class="quota-group-name">Gemini Models</span>
            ${geminiRouting.pillHtml}
          </div>
          ${renderQuotaRow('5-Hour Sliding Limit', gemini5h)}
          ${renderQuotaRow('Weekly Sliding Limit', geminiWeekly)}
          ${geminiModels.html || (isGeminiUnentitled ? '<div class="category-unentitled-empty">No Gemini entitlement on this account</div>' : '')}
        </div>

        ${extraHtml}
      </div>
    `;

    // Total entitled, non-disabled categories for this account
    const rawEntitledCats = ['claude_gpt', 'gemini'].filter(c => !(c === 'claude_gpt' ? isClaudeUnentitled : isGeminiUnentitled));
    const entitledCats = rawEntitledCats.length > 0 ? rawEntitledCats : ['claude_gpt', 'gemini'];
    const enabledEntitledCats = entitledCats.filter(c => !disabledCats.includes(c));
    const activeEntitledCount = activeCats.filter(c => entitledCats.includes(c)).length;
    const allEntitledActive = entitledCats.length > 0 && activeEntitledCount === entitledCats.length;

    const trackedEnabledCats = enabledEntitledCats.filter(c => {
      if (c === 'claude_gpt') return hasClaudeBuckets;
      if (c === 'gemini') return hasGeminiBuckets;
      return false;
    });
    const isAllExhausted = trackedEnabledCats.length > 0 && trackedEnabledCats.every(c => {
      if (c === 'claude_gpt') return isClaudeExhausted;
      if (c === 'gemini') return isGeminiExhausted;
      return false;
    });

    const visiblePinnedGroups = claudeModels.pinnedCount + geminiModels.pinnedCount;
    const fallbackPinnedCount = (rules.length === 0 && Array.isArray(acc.active_models)) ? acc.active_models.length : 0;
    const pinnedGroupCount = visiblePinnedGroups > 0 ? visiblePinnedGroups : fallbackPinnedCount;

    // Status badge formatting
    let statusBadgeClass = 'badge-neutral';
    let statusText = 'STANDBY';
    if (acc.status === 'error') {
      statusBadgeClass = 'badge-danger';
      statusText = 'ERROR';
    } else if (acc.status === 'disabled') {
      statusBadgeClass = 'badge-neutral';
      statusText = 'DISABLED';
    } else if (activeEntitledCount > 0) {
      statusBadgeClass = 'badge-success';
      statusText = `ROUTING (${activeEntitledCount}/${entitledCats.length})`;
    } else if (pinnedGroupCount > 0) {
      statusBadgeClass = 'badge-success';
      statusText = `ROUTING (${pinnedGroupCount} MODEL${pinnedGroupCount > 1 ? 'S' : ''})`;
    } else if (isAllExhausted || (buckets.length === 0 && acc.status === 'exhausted')) {
      statusBadgeClass = 'badge-danger';
      statusText = 'EXHAUSTED';
    }

    const cardTitle = isPrivacyMode ? '[Protected in Privacy Mode]' : escapeHtml(acc.email);
    const copyTitle = isPrivacyMode ? 'Copy redacted email' : 'Copy email address';
    const singleEntitledCat = entitledCats.length === 1 ? entitledCats[0] : 'all';
    const singleEntitledLabel = singleEntitledCat === 'claude_gpt' ? 'Claude & GPT' : 'Gemini';
    const activateBtnLabel = singleEntitledCat === 'all' ? 'Activate All Categories' : `Activate ${singleEntitledLabel}`;
    const activateBtnTitle = singleEntitledCat === 'all'
      ? 'Activate all model categories on this account'
      : `Activate ${singleEntitledLabel} on this account`;
    const activePillLabel = singleEntitledCat === 'all' ? 'All Categories Active' : `${singleEntitledLabel} Active`;

    card.innerHTML = `
      <div class="account-header">
        <div class="account-info">
          <div class="account-email" title="${cardTitle}">
            ${escapeHtml(acc.email)}
          </div>
          <div class="account-id-row">
            <span class="account-id-chip">ID: ${escapeHtml(acc.id.slice(0, 8))}</span>
            <button class="copy-btn btn-copy-email" data-email="${escapeHtml(acc.email)}" title="${copyTitle}" aria-label="Copy email">
              <svg width="12" height="12" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z" />
              </svg>
            </button>
            <span class="account-plan-wrap">
              <button type="button" class="account-plan-badge" data-id="${escapeHtml(acc.id)}" title="Click to change subscription plan &amp; monthly cost">${escapeHtml(formatPlanBadge(acc.plan_tier, acc.monthly_cost_usd))}</button>
            </span>
          </div>
        </div>
        <div class="badge ${statusBadgeClass}">
          ${escapeHtml(statusText)}
        </div>
      </div>

      <div class="quota-matrix">
        ${quotaBodyHtml}
      </div>

      <div class="account-actions">
        ${isActive && allEntitledActive ? `
          <div class="active-pill" aria-current="true">
            ${escapeHtml(activePillLabel)}
          </div>
        ` : (!isActive && allEntitledActive ? `
          <button class="btn btn-primary btn-switch-account" data-id="${escapeHtml(acc.id)}" data-category="${singleEntitledCat}" style="flex: 1;" title="Synchronize this account as primary active proxy login">
            Set as Primary Active
          </button>
        ` : `
          <button class="btn btn-secondary btn-switch-account" data-id="${escapeHtml(acc.id)}" data-category="${singleEntitledCat}" style="flex: 1;" title="${escapeHtml(activateBtnTitle)}">
            ${escapeHtml(activateBtnLabel)}
          </button>
        `)}
        <button class="btn btn-danger-subtle btn-delete-account" data-id="${escapeHtml(acc.id)}" title="Remove Account" aria-label="Remove Account">
          <svg width="15" height="15" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
          </svg>
        </button>
      </div>
    `;

    // Bind copy email
    const copyBtn = card.querySelector('.btn-copy-email');
    if (copyBtn) {
      copyBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        const toCopy = isPrivacyMode ? '[redacted@email.com]' : acc.email;
        copyToClipboard(toCopy, isPrivacyMode ? 'Redacted email' : 'Account email');
      });
    }

    // Bind inline plan tier selector
    const planBadge = card.querySelector('.account-plan-badge');
    if (planBadge) {
      planBadge.addEventListener('click', (e) => {
        e.stopPropagation();
        const wrap = planBadge.parentElement;
        if (!wrap) return;
        const select = document.createElement('select');
        select.className = 'account-plan-select';
        const curTier = acc.plan_tier || 'ai_pro';
        const opts = [
          { val: 'ai_pro:20', label: 'AI Pro ($20/mo)', tier: 'ai_pro' },
          { val: 'ai_ultra:250', label: 'AI Ultra ($250/mo)', tier: 'ai_ultra' },
          { val: 'free:0', label: 'Free ($0/mo)', tier: 'free' },
          { val: 'custom', label: 'Custom $/mo...', tier: 'custom' }
        ];
        opts.forEach(o => {
          const opt = document.createElement('option');
          opt.value = o.val;
          opt.textContent = o.label;
          if (o.tier === curTier) opt.selected = true;
          select.appendChild(opt);
        });
        wrap.innerHTML = '';
        wrap.appendChild(select);
        select.focus();

        let committing = false;
        const commitPlan = async () => {
          if (committing) return;
          committing = true;
          try {
            const val = select.value;
            let nextTier = 'ai_pro';
            let nextCost = 20;
            if (val === 'custom') {
              const entered = typeof window !== 'undefined' && typeof window.prompt === 'function'
                ? window.prompt('Monthly subscription USD:', String(acc.monthly_cost_usd ?? 20))
                : null;
              if (entered === null) {
                renderAccountsGrid();
                return;
              }
              const parsed = parseFloat(entered);
              if (isNaN(parsed) || parsed < 0) {
                showToast('Invalid monthly cost', 'error');
                renderAccountsGrid();
                return;
              }
              nextTier = 'custom';
              nextCost = parsed;
            } else {
              const parts = val.split(':');
              nextTier = parts[0] || 'ai_pro';
              nextCost = parseFloat(parts[1] || '20');
            }
            await updateAccountPlan(acc.id, nextTier, nextCost);
          } finally {
            committing = false;
          }
        };
        select.addEventListener('change', commitPlan);
        select.addEventListener('keydown', (ev) => {
          if (ev.key === 'Escape') {
            ev.stopPropagation();
            committing = true;
            renderAccountsGrid();
          }
        });
        select.addEventListener('blur', () => {
          if (!committing) renderAccountsGrid();
        });
      });
    }

    // Bind switch button
    const switchBtn = card.querySelector('.btn-switch-account');
    if (switchBtn) {
      switchBtn.addEventListener('click', () => handleSwitchAccount(acc.id, switchBtn.dataset.category || 'all'));
    }

    card.querySelectorAll('.pill-label-zone').forEach(btn => {
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        handleSwitchAccount(btn.dataset.id, btn.dataset.category);
      });
    });

    card.querySelectorAll('.pill-action-zone').forEach(btn => {
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        const id = btn.dataset.id;
        const cat = btn.dataset.category;
        const nextMode = btn.dataset.nextMode;
        if (nextMode) {
          const activeAccount = rawAccountsData.find(a => (a.active_categories || []).includes(cat));
          const targetId = activeAccount ? activeAccount.id : id;
          handleToggleCategoryMode(targetId, cat, nextMode);
        } else {
          handleToggleCategoryExclusion(id, cat, btn.dataset.nextEnabled === 'true');
        }
      });
    });

    // Bind model priority pin buttons
    card.querySelectorAll('.model-pin-btn').forEach(pinBtn => {
      pinBtn.addEventListener('click', e => {
        e.preventDefault();
        e.stopPropagation();
        const nextActive = pinBtn.dataset.pinned !== 'true';
        handleToggleModelPriority(acc.id, pinBtn.dataset.modelIds, nextActive, pinBtn.dataset.baseName);
      });
    });

    // Bind fallback popovers across model rows
    card.querySelectorAll('.model-fallback-btn').forEach(fallbackBtn => {
      fallbackBtn.addEventListener('click', e => {
        e.preventDefault();
        e.stopPropagation();
        openFallbackPopover(fallbackBtn, fallbackBtn.dataset.modelIds, fallbackBtn.dataset.baseName, acc);
      });
    });

    // Bind safe two-step delete button (inline confirmation without window.confirm)
    const deleteBtn = card.querySelector('.btn-delete-account');
    if (deleteBtn) {
      let confirmTimeout = null;
      deleteBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        if (deleteBtn.classList.contains('btn-danger-confirm')) {
          clearTimeout(confirmTimeout);
          handleDeleteAccount(acc.id, acc.email);
        } else {
          deleteBtn.classList.add('btn-danger-confirm');
          deleteBtn.title = 'Click again to confirm removal';
          deleteBtn.innerHTML = `
            <svg width="15" height="15" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" />
            </svg>
          `;
          const displayEmail = isPrivacyMode ? '[redacted@email.com]' : acc.email;
          showToast(`Click the red checkmark to confirm removal of ${displayEmail}`, 'info', 3500);

          confirmTimeout = setTimeout(() => {
            deleteBtn.classList.remove('btn-danger-confirm');
            deleteBtn.title = 'Remove Account';
            deleteBtn.innerHTML = `
              <svg width="15" height="15" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
              </svg>
            `;
          }, 3500);
        }
      });
    }

    return card;
  }

  // Live real-time cooldown and refresh ticker (ticks every 1s without HTTP requests)
  function updateCooldownTimers() {
    const alerts = document.querySelectorAll('.cooldown-alert[data-reset-time]');
    alerts.forEach(alertEl => {
      const resetTimeStr = alertEl.getAttribute('data-reset-time');
      const timerSpan = alertEl.querySelector('.cooldown-timer');
      const dot = alertEl.querySelector('.cooldown-dot');
      if (timerSpan && resetTimeStr) {
        const remainingSec = getRemainingSeconds(resetTimeStr);
        if (remainingSec <= 0) {
          timerSpan.textContent = 'Reset ready';
          alertEl.style.color = 'var(--color-success)';
          if (dot) dot.classList.add('ready');

          const group = alertEl.closest('.quota-group');
          if (group) {
            const hasActiveCooldown = Array.from(group.querySelectorAll('.cooldown-alert[data-reset-time]')).some(a => {
              const rStr = a.getAttribute('data-reset-time');
              return rStr && getRemainingSeconds(rStr) > 0;
            });
            if (!hasActiveCooldown) {
              group.classList.remove('bucket-exhausted');
            }
          }
        } else {
          timerSpan.textContent = formatRemainingDuration(remainingSec);
          if (dot) dot.classList.remove('ready');
        }
      }
    });

    const refreshStatuses = document.querySelectorAll('.quota-refresh-status[data-reset-time]');
    refreshStatuses.forEach(el => {
      const resetTimeStr = el.getAttribute('data-reset-time');
      const timerSpan = el.querySelector('.quota-refresh-timer');
      if (timerSpan && resetTimeStr) {
        const remainingSec = getRemainingSeconds(resetTimeStr);
        if (remainingSec <= 0) {
          el.className = 'quota-refresh-status text-success quota-status-available';
          el.innerHTML = '<span>Quota available</span>';
          el.removeAttribute('data-reset-time');
        } else {
          timerSpan.textContent = formatRefreshDuration(remainingSec);
        }
      }
    });
  }

  // =========================================================================
  // Model Fallback Configuration & Dynamic Discovery
  // =========================================================================

  async function fetchConfig() {
    try {
      const res = await fetch('/api/config');
      if (!res.ok) return;
      currentAppConfig = await res.json();
      renderFallbackPolicyBar();
    } catch (err) {
      console.warn('Failed to fetch config:', err);
    }
  }

  async function fetchModels() {
    if (refreshModelsIcon) {
      refreshModelsIcon.style.transition = 'transform 0.5s ease-in-out';
      refreshModelsIcon.style.transform = 'rotate(360deg)';
    }

    try {
      const res = await fetch('/api/models');
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      rawModelsData = Array.isArray(data.models) ? data.models : [];

      if (modelsSourceBadge) {
        if (data.source === 'language_server') {
          modelsSourceBadge.textContent = 'Antigravity IDE (Live)';
          modelsSourceBadge.className = 'badge badge-success mono';
          modelsSourceBadge.title = 'Discovered dynamically from running language_server';
        } else if (data.source === 'cloud_code_pa' || data.source === 'quota_buckets') {
          modelsSourceBadge.textContent = 'Cloud Code PA (Live)';
          modelsSourceBadge.className = 'badge badge-info mono';
          modelsSourceBadge.title = 'Discovered dynamically from Google Cloud Code PA API';
        } else {
          modelsSourceBadge.textContent = 'Standard Catalog';
          modelsSourceBadge.className = 'badge badge-neutral mono';
          modelsSourceBadge.title = 'Built-in standard model catalog';
        }
      }

      renderAccountsGrid();
    } catch (err) {
      console.warn('Failed to fetch models:', err);
      if (modelsSourceBadge) {
        modelsSourceBadge.textContent = 'Catalog (Offline)';
        modelsSourceBadge.className = 'badge badge-warning mono';
      }
    } finally {
      setTimeout(() => {
        if (refreshModelsIcon) {
          refreshModelsIcon.style.transition = 'none';
          refreshModelsIcon.style.transform = 'rotate(0deg)';
        }
      }, 500);
    }
  }

  function isInternalOrPreviewModel(modelId) {
    const mid = (modelId || '').toLowerCase();
    if (mid.startsWith('chat_') || mid.startsWith('tab_') || mid.includes('preview')) {
      return true;
    }
    if (mid === 'gemini-3-flash' || mid.includes('flash-image') ||
        mid.startsWith('gemini-3.5-flash') || mid.startsWith('gemini-3.1-flash') ||
        mid.endsWith('-tiered')) {
      return true;
    }
    return false;
  }

  function getModelRuleBucket(r) {
    if (!r) return null;
    const mid = (r.model_id || r.id || '').toLowerCase();
    const cat = (r.category || '').toLowerCase();
    if (mid.includes('disabled')) {
      return null;
    }
    if (cat === 'claude_gpt' || /claude|gpt|sonnet|opus|haiku|3p|openai|anthropic/i.test(mid)) {
      return 'claude';
    }
    return 'gemini';
  }

  function getModelRuleCategory(r) {
    if (!r) return 'unknown';
    const mid = (r.model_id || r.id || '').toLowerCase();
    const cat = (r.category || '').toLowerCase();
    if (mid.includes('disabled')) {
      return null;
    }
    if (cat === 'claude_gpt' || /claude|gpt|sonnet|opus|haiku|3p|openai|anthropic/i.test(mid)) {
      return 'claude';
    }
    if (isInternalOrPreviewModel(mid)) {
      return 'preview';
    }
    return 'gemini';
  }

  function getCandidateModels() {
    const map = new Map();
    (rawModelsData || []).forEach(m => {
      if (m && m.id && !map.has(m.id)) {
        map.set(m.id, m);
      }
    });
    (rawAccountsData || []).forEach(acc => {
      (acc.model_rules || []).forEach(r => {
        if (r && r.model_id && !map.has(r.model_id)) {
          map.set(r.model_id, {
            id: r.model_id,
            display_name: r.display_name || r.model_id,
            category: r.category || 'unknown',
            recommended: false
          });
        }
      });
    });
    return Array.from(map.values());
  }

  let activePopoverTrigger = null;
  let activePopoverAccount = null;

  function closeFallbackPopover() {
    const popover = document.getElementById('fallback-popover');
    if (popover) {
      popover.hidden = true;
    }
    activePopoverTrigger = null;
    activePopoverAccount = null;
  }

  function positionPopover(triggerEl, popover) {
    if (!triggerEl || !popover) return;
    const rect = triggerEl.getBoundingClientRect();
    popover.hidden = false;

    const popoverRect = popover.getBoundingClientRect();
    const popoverWidth = popoverRect.width || 440;
    const popoverHeight = popoverRect.height || 420;

    const margin = 12;
    // Align right edge with trigger button
    let left = rect.right - popoverWidth;
    if (left < margin) left = margin;
    if (left + popoverWidth > window.innerWidth - margin) {
      left = window.innerWidth - popoverWidth - margin;
    }

    let top = rect.bottom + 8;
    if (top + popoverHeight > window.innerHeight - margin) {
      const topAbove = rect.top - popoverHeight - 8;
      if (topAbove >= margin) {
        top = topAbove;
      }
    }

    popover.style.left = `${Math.round(left)}px`;
    popover.style.top = `${Math.round(top)}px`;
  }

  function openFallbackPopover(triggerEl, modelIdsStr, baseName, account) {
    const popover = document.getElementById('fallback-popover');
    if (!popover) {
      console.error('fallback-popover element not found in DOM');
      return;
    }

    activePopoverTrigger = triggerEl;
    activePopoverAccount = account;

    try {
      const titleEl = document.getElementById('popover-title');
      const accountTagEl = document.getElementById('popover-account-tag');
      const tierGroup = document.getElementById('popover-primary-tier-group');
      const selectPrimary = document.getElementById('popover-select-primary');
      const selectSecondary = document.getElementById('popover-select-secondary');
      const btnDisable = document.getElementById('btn-disable-fallback');
      const radioPool = document.getElementById('strategy-pool-first');
      const radioAccount = document.getElementById('strategy-account-first');
      const explanationText = document.getElementById('popover-explanation-text');
      const warningNote = document.getElementById('popover-account-warning');

      if (titleEl) titleEl.textContent = account ? `Model Fallback: ${baseName || 'Model'}` : 'Global 429 Fallback Policy';
      if (accountTagEl) {
        const rawEmail = account?.email || 'Global Pool';
        const displayEmail = account ? (isPrivacyMode ? '[redacted@email.com]' : rawEmail) : 'Global Pool';
        accountTagEl.textContent = account ? `Triggered from ${displayEmail}` : 'Applies across all pooled accounts';
      }

      // Set strategy radio based on current config
      const currentStrat = currentAppConfig.fallback_strategy || 'pool_first';
      if (currentStrat === 'account_first') {
        if (radioAccount) radioAccount.checked = true;
      } else {
        if (radioPool) radioPool.checked = true;
      }

      const allCandidates = getCandidateModels();
      const ids = (modelIdsStr || '').split(',').filter(Boolean);

      if (ids.length === 0 && tierGroup && selectPrimary) {
        tierGroup.style.display = 'block';
        const priLabel = tierGroup.querySelector('label[for="popover-select-primary"]');
        if (priLabel) priLabel.textContent = 'Primary Model';
        const primaryChoices = allCandidates.filter(m => !isInternalOrPreviewModel(m.id));
        selectPrimary.innerHTML = primaryChoices.map(m => {
          const label = m.display_name || m.id;
          const isSel = m.id === currentAppConfig.model_primary;
          return `<option value="${escapeHtml(m.id)}" ${isSel ? 'selected' : ''}>${escapeHtml(label)}</option>`;
        }).join('');
      } else if (ids.length > 1 && tierGroup && selectPrimary) {
        tierGroup.style.display = 'block';
        const priLabel = tierGroup.querySelector('label[for="popover-select-primary"]');
        if (priLabel) priLabel.textContent = 'Primary Tier / Variant';
        selectPrimary.innerHTML = ids.map(id => {
          const m = allCandidates.find(rm => rm.id === id);
          const label = m?.display_name || id;
          const isSel = id === currentAppConfig.model_primary;
          return `<option value="${escapeHtml(id)}" ${isSel ? 'selected' : ''}>${escapeHtml(label)}</option>`;
        }).join('');
      } else if (selectPrimary) {
        if (tierGroup) tierGroup.style.display = 'none';
        const singleId = ids[0] || '';
        const m = allCandidates.find(rm => rm.id === singleId);
        selectPrimary.innerHTML = `<option value="${escapeHtml(singleId)}" selected>${escapeHtml(m?.display_name || baseName || singleId)}</option>`;
      }

      function updateExplanationAndWarnings() {
        if (!explanationText || !selectPrimary || !selectSecondary) return;
        const priOption = selectPrimary.options[selectPrimary.selectedIndex];
        const secOption = selectSecondary.options[selectSecondary.selectedIndex];
        const priName = priOption?.text || baseName || 'Primary Model';
        const secName = secOption?.text || 'Fallback Model';
        const isPoolFirst = radioPool?.checked;

        if (isPoolFirst) {
          explanationText.innerHTML = `When <strong>${escapeHtml(priName)}</strong> encounters HTTP 429, the switcher rotates through all available pool accounts for <strong>${escapeHtml(priName)}</strong> first. If the entire pool is exhausted, it switches to <strong>${escapeHtml(secName)}</strong>.`;
          if (warningNote) warningNote.style.display = 'none';
        } else {
          explanationText.innerHTML = `When <strong>${escapeHtml(priName)}</strong> encounters HTTP 429, the switcher retries with <strong>${escapeHtml(secName)}</strong> on this account first before rotating accounts.`;
          const secId = selectSecondary.value;
          const isEnabledOnThisAccount = (account?.model_rules || []).some(r => r.model_id === secId);
          if (account && !isEnabledOnThisAccount && warningNote) {
            warningNote.style.display = 'block';
            warningNote.innerHTML = `⚠️ <strong>${escapeHtml(secName)}</strong> is only available on other accounts in the pool. When 429 occurs, failover will rotate to an account that supports it.`;
          } else if (warningNote) {
            warningNote.style.display = 'none';
          }
        }
      }

      function populateSecondarySelect() {
        if (!selectSecondary || !selectPrimary) return;
        const currentPri = selectPrimary.value;
        const currentSec = currentAppConfig.model_secondary;

        const allowed = allCandidates.filter(m => m.id !== currentPri && !isInternalOrPreviewModel(m.id));

        let html = '';
        if (!account) {
          if (allowed.length > 0) {
            html += '<optgroup label="Available in Pool">';
            allowed.forEach(m => {
              const sel = m.id === currentSec ? 'selected' : '';
              const star = m.recommended ? ' ★' : '';
              html += `<option value="${escapeHtml(m.id)}" ${sel}>${escapeHtml(m.display_name || m.id)}${star}</option>`;
            });
            html += '</optgroup>';
          }
        } else {
          const thisAccRules = account.model_rules || [];
          const thisAccModels = [];
          const otherAccModels = [];

          allowed.forEach(m => {
            const rule = thisAccRules.find(r => r.model_id === m.id);
            if (rule) {
              thisAccModels.push(m);
            } else {
              const otherAcc = (rawAccountsData || []).find(a => a.id !== account.id && (a.model_rules || []).some(r => r.model_id === m.id));
              otherAccModels.push({ model: m, otherAccount: otherAcc });
            }
          });

          const thisEmail = isPrivacyMode ? '[redacted@email.com]' : (account.email || 'this account');
          if (thisAccModels.length > 0) {
            html += `<optgroup label="Available on ${escapeHtml(thisEmail)} (This Account)">`;
            thisAccModels.forEach(m => {
              const sel = m.id === currentSec ? 'selected' : '';
              const star = m.recommended ? ' ★' : '';
              html += `<option value="${escapeHtml(m.id)}" ${sel}>${escapeHtml(m.display_name || m.id)}${star}</option>`;
            });
            html += '</optgroup>';
          }

          if (otherAccModels.length > 0) {
            html += '<optgroup label="Available on other accounts in pool">';
            otherAccModels.forEach(({ model, otherAccount }) => {
              const sel = model.id === currentSec ? 'selected' : '';
              const otherEmail = otherAccount ? (isPrivacyMode ? '[redacted@email.com]' : otherAccount.email) : '';
              const accTag = otherEmail ? ` [${otherEmail}]` : '';
              html += `<option value="${escapeHtml(model.id)}" ${sel}>${escapeHtml(model.display_name || model.id)}${escapeHtml(accTag)}</option>`;
            });
            html += '</optgroup>';
          }
        }

        selectSecondary.innerHTML = html;
        updateExplanationAndWarnings();
      }

      populateSecondarySelect();
      if (selectPrimary) {
        selectPrimary.onchange = () => {
          populateSecondarySelect();
          updateExplanationAndWarnings();
        };
      }
      if (selectSecondary) {
        selectSecondary.onchange = updateExplanationAndWarnings;
      }
      if (radioPool) radioPool.onchange = updateExplanationAndWarnings;
      if (radioAccount) radioAccount.onchange = updateExplanationAndWarnings;

      const isCurrentlyActivePrimary = Boolean(currentAppConfig.fallback_secondary_enabled) && (ids.length === 0 || ids.includes(currentAppConfig.model_primary));
      if (btnDisable) {
        btnDisable.style.display = isCurrentlyActivePrimary ? 'inline-block' : 'none';
      }

      positionPopover(triggerEl, popover);
    } catch (err) {
      console.error('Error opening fallback popover:', err);
      showToast(`Error opening popover: ${err.message}`, 'error', 4000);
    }
  }

  async function saveFallbackPolicy(primaryId, secondaryId, enabled, strategy) {
    const strat = strategy || (document.getElementById('strategy-pool-first')?.checked ? 'pool_first' : 'account_first');
    const payload = {
      model_primary: primaryId,
      model_secondary: secondaryId,
      fallback_secondary_enabled: enabled,
      fallback_strategy: strat
    };

    const res = await fetch('/api/config', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });

    if (!res.ok) {
      const errData = await res.json().catch(() => ({}));
      throw new Error(errData?.error?.message || `HTTP ${res.status}`);
    }

    const updated = await res.json();
    currentAppConfig = updated;
    renderFallbackPolicyBar();
    const candidates = getCandidateModels();
    const priDisplay = candidates.find(m => m.id === updated.model_primary)?.display_name || updated.model_primary;
    const secDisplay = candidates.find(m => m.id === updated.model_secondary)?.display_name || updated.model_secondary;
    const stratLabel = updated.fallback_strategy === 'account_first' ? 'Same-account first' : 'Pool-first';
    if (enabled) {
      showToast(`Model fallback active: ${priDisplay} ↪ ${secDisplay} (${stratLabel})`, 'success', 3000);
    } else {
      showToast('Model fallback disabled', 'info', 2500);
    }
    renderAccountsGrid();
  }

  function setupFallbackPopoverEvents() {
    const popover = document.getElementById('fallback-popover');
    if (!popover) return;

    const btnClose = document.getElementById('btn-close-fallback-popover');
    const btnCancel = document.getElementById('btn-cancel-fallback');
    const btnSave = document.getElementById('btn-save-fallback');
    const btnDisable = document.getElementById('btn-disable-fallback');
    const selectPrimary = document.getElementById('popover-select-primary');
    const selectSecondary = document.getElementById('popover-select-secondary');

    if (btnClose) btnClose.onclick = closeFallbackPopover;
    if (btnCancel) btnCancel.onclick = closeFallbackPopover;

    document.addEventListener('pointerdown', e => {
      if (!popover.hidden) {
        if (!popover.contains(e.target) && !e.target.closest('.model-fallback-btn')) {
          closeFallbackPopover();
        }
      }
    });

    document.addEventListener('keydown', e => {
      if (e.key === 'Escape' && !popover.hidden) {
        closeFallbackPopover();
      }
    });

    window.addEventListener('resize', () => {
      if (!popover.hidden && activePopoverTrigger) {
        positionPopover(activePopoverTrigger, popover);
      }
    });

    if (btnSave) {
      btnSave.onclick = async () => {
        const pri = selectPrimary?.value;
        const sec = selectSecondary?.value;
        if (!pri || !sec) {
          showToast('Please select both primary and fallback models', 'warning', 3000);
          return;
        }
        if (pri === sec) {
          showToast('Primary and fallback models must be distinct', 'warning', 3000);
          return;
        }
        btnSave.disabled = true;
        btnSave.textContent = 'Saving...';
        try {
          const strat = document.getElementById('strategy-pool-first')?.checked ? 'pool_first' : 'account_first';
          await saveFallbackPolicy(pri, sec, true, strat);
          closeFallbackPopover();
        } catch (err) {
          showToast(err.message || 'Failed to update fallback policy', 'error');
        } finally {
          btnSave.disabled = false;
          btnSave.textContent = 'Save Policy';
        }
      };
    }

    if (btnDisable) {
      btnDisable.onclick = async () => {
        btnDisable.disabled = true;
        btnDisable.textContent = 'Removing...';
        try {
          await saveFallbackPolicy(currentAppConfig.model_primary, currentAppConfig.model_secondary, false);
          closeFallbackPopover();
        } catch (err) {
          showToast(err.message || 'Failed to update fallback policy', 'error');
        } finally {
          btnDisable.disabled = false;
          btnDisable.textContent = 'Remove Fallback';
        }
      };
    }
  }

  // =========================================================================
  // Token Metrics & 14-Day Timeline Visualizer (Bug Fix & Redesign)
  // =========================================================================

  async function fetchMetrics() {
    try {
      const tzInfo = getClientTimezoneInfo();
      const res = await fetch(
        `/api/metrics?period=${encodeURIComponent(currentPeriod)}` +
        `&tz=${encodeURIComponent(tzInfo.tz)}` +
        `&tz_offset=${encodeURIComponent(tzInfo.offsetMinutes)}`
      );
      if (!res.ok) return;
      const data = await res.json();

      // Quick Stats
      if (data.summary) {
        const todayTokens = data.summary.today?.total_tokens ?? 0;
        const todayReqs = data.summary.today?.total_requests ?? 0;
        const allTimeTokens = data.summary.all_time?.total_tokens ?? 0;
        const allTimeReqs = data.summary.all_time?.total_requests ?? 0;

        const tokensTodayEl = document.getElementById('tokens-today');
        if (tokensTodayEl) {
          tokensTodayEl.textContent = formatCompactNumber(todayTokens);
          tokensTodayEl.title = `${formatNumber(todayTokens)} tokens`;
        }

        const requestsTodayEl = document.getElementById('requests-today');
        if (requestsTodayEl) {
          requestsTodayEl.textContent = `${formatNumber(todayReqs)} requests today`;
        }

        const tokensAllTimeEl = document.getElementById('tokens-alltime');
        if (tokensAllTimeEl) {
          tokensAllTimeEl.textContent = formatCompactNumber(allTimeTokens);
          tokensAllTimeEl.title = `${formatNumber(allTimeTokens)} tokens`;
        }

        const requestsAllTimeEl = document.getElementById('requests-alltime');
        if (requestsAllTimeEl) {
          requestsAllTimeEl.textContent = `${formatNumber(allTimeReqs)} requests all time`;
        }

        // Active period metrics tiles
        let periodSummary = data.summary.all_time;
        if (currentPeriod === 'day') periodSummary = data.summary.today;
        else if (currentPeriod === 'week') periodSummary = data.summary.this_week;
        else if (currentPeriod === 'month') periodSummary = data.summary.this_month;

        if (periodSummary) {
          const promptEl = document.getElementById('metric-prompt');
          if (promptEl) {
            promptEl.textContent = formatCompactNumber(periodSummary.total_prompt_tokens);
            promptEl.title = `${formatNumber(periodSummary.total_prompt_tokens)} prompt tokens`;
          }

          const candEl = document.getElementById('metric-candidates');
          if (candEl) {
            candEl.textContent = formatCompactNumber(periodSummary.total_candidates_tokens);
            candEl.title = `${formatNumber(periodSummary.total_candidates_tokens)} candidates tokens`;
          }

          const cachedEl = document.getElementById('metric-cached');
          if (cachedEl) {
            cachedEl.textContent = formatCompactNumber(periodSummary.total_cached_content_tokens);
            cachedEl.title = `${formatNumber(periodSummary.total_cached_content_tokens)} cached context tokens`;
          }

          const reqsEl = document.getElementById('metric-requests');
          if (reqsEl) {
            reqsEl.textContent = formatNumber(periodSummary.total_requests);
          }
        }
      }

      // Render 14-Day Timeline Chart
      rawTimelineData = Array.isArray(data.timeline) ? data.timeline : [];
      renderTimelineChart(rawTimelineData);
    } catch (e) {
      console.warn('Failed to fetch metrics:', e);
    }
  }

  // Comprehensive Chart & Tooltip Implementation
  function renderTimelineChart(timeline) {
    if (!barsTrack || !chartXAxis) return;

    barsTrack.innerHTML = '';
    chartXAxis.innerHTML = '';
    hideChartTooltip();

    if (!timeline || timeline.length === 0) {
      barsTrack.innerHTML = `
        <div style="width: 100%; height: 100%; display: flex; align-items: center; justify-content: center;" class="text-muted text-xs">
          No requests recorded in this 14-day window.
        </div>
      `;
      if (gridMaxLabel) gridMaxLabel.textContent = '--';
      if (gridMidLabel) gridMidLabel.textContent = '--';
      return;
    }

    const maxTokens = Math.max(10, ...timeline.map(d => d.total_tokens || 0));

    // Update Y-Axis Scale Labels
    if (gridMaxLabel) gridMaxLabel.textContent = formatCompactNumber(maxTokens);
    if (gridMidLabel) gridMidLabel.textContent = formatCompactNumber(Math.round(maxTokens / 2));

    const todayStr = getLocalDateStr();

    // Render columns
    timeline.forEach((item, index) => {
      const total = item.total_tokens || 0;
      const prompt = item.prompt_tokens || 0;
      const candidates = item.candidates_tokens || 0;
      const reqs = item.request_count || 0;

      const column = document.createElement('div');
      column.className = 'chart-column';
      column.setAttribute('tabindex', '0');
      column.setAttribute('role', 'button');
      column.setAttribute('data-index', index);
      column.setAttribute('aria-label', `${item.date}: ${formatNumber(total)} tokens across ${reqs} requests`);

      // Height calculation
      let barHeightPct = 0;
      if (total > 0) {
        barHeightPct = Math.max(4, Math.round((total / maxTokens) * 100));
      }

      // Proportional prompt vs candidates inside stacked bar with guaranteed minimum visible slice
      let candidatesHeightPct = 0;
      let promptHeightPct = 100;

      if (total > 0 && candidates > 0) {
        const rawRatio = candidates / total;
        // Ensure candidates has at least 2% height if > 0 so it's discernible
        candidatesHeightPct = Math.max(2, Math.round(rawRatio * 100));
        promptHeightPct = 100 - candidatesHeightPct;
      }

      column.innerHTML = `
        <div class="bar-stack" style="height: ${total === 0 ? '3px' : barHeightPct + '%'}; ${total === 0 ? 'background: var(--border-strong); opacity: 0.35;' : ''}">
          ${total > 0 ? `
            <div class="bar-seg-candidates" style="height: ${candidatesHeightPct}%;"></div>
            <div class="bar-seg-prompt" style="height: ${promptHeightPct}%;"></div>
          ` : ''}
        </div>
      `;

      // Event listeners for hover, touch, click, keyboard
      const onSelect = () => selectChartColumn(index, column, item);
      column.addEventListener('pointerenter', onSelect);
      column.addEventListener('focus', onSelect);
      column.addEventListener('click', onSelect);
      column.addEventListener('keydown', (e) => handleChartKeydown(e, index));

      barsTrack.appendChild(column);

      // X-Axis Date label
      const dateLabel = document.createElement('span');
      dateLabel.className = `x-axis-label ${item.date === todayStr ? 'is-today' : ''}`;
      dateLabel.textContent = formatDateLabel(item.date);
      dateLabel.title = item.date;
      chartXAxis.appendChild(dateLabel);
    });

    // Reset inspection banner
    resetInspector();
  }

  // Handle keyboard navigation between bars
  function handleChartKeydown(e, currentIndex) {
    if (e.key === 'ArrowRight' && currentIndex < rawTimelineData.length - 1) {
      e.preventDefault();
      const nextCol = barsTrack.querySelector(`[data-index="${currentIndex + 1}"]`);
      if (nextCol) nextCol.focus();
    } else if (e.key === 'ArrowLeft' && currentIndex > 0) {
      e.preventDefault();
      const prevCol = barsTrack.querySelector(`[data-index="${currentIndex - 1}"]`);
      if (prevCol) prevCol.focus();
    } else if (e.key === 'Home') {
      e.preventDefault();
      const firstCol = barsTrack.querySelector(`[data-index="0"]`);
      if (firstCol) firstCol.focus();
    } else if (e.key === 'End') {
      e.preventDefault();
      const lastCol = barsTrack.querySelector(`[data-index="${rawTimelineData.length - 1}"]`);
      if (lastCol) lastCol.focus();
    } else if (e.key === 'Escape') {
      hideChartTooltip();
      resetInspector();
    }
  }

  // Select column and display non-clipped tooltip and inspection header
  function selectChartColumn(index, columnEl, item) {
    selectedColumnIndex = index;

    // Highlight active column
    const allCols = barsTrack.querySelectorAll('.chart-column');
    allCols.forEach(col => col.classList.remove('is-selected'));
    columnEl.classList.add('is-selected');

    const total = item.total_tokens || 0;
    const prompt = item.prompt_tokens || 0;
    const candidates = item.candidates_tokens || 0;
    const reqs = item.request_count || 0;

    // 1. Update Inspection Header (Always visible, non-blocking on all devices)
    if (inspectorDate && inspectorData) {
      inspectorDate.textContent = item.date;
      inspectorData.innerHTML = `
        <div class="inspector-chip">
          <span class="text-primary font-bold tabular-nums">${formatNumber(total)}</span>
          <span class="text-muted text-xs">tokens</span>
        </div>
        <div class="inspector-chip">
          <span class="inspector-chip-dot" style="background: var(--chart-prompt);"></span>
          <span class="text-accent tabular-nums">${formatNumber(prompt)}</span>
          <span class="text-muted text-xs">prompt</span>
        </div>
        <div class="inspector-chip">
          <span class="inspector-chip-dot" style="background: var(--chart-candidates);"></span>
          <span class="text-success tabular-nums">${formatNumber(candidates)}</span>
          <span class="text-muted text-xs">candidates</span>
        </div>
        <div class="inspector-chip">
          <span class="text-primary tabular-nums">${formatNumber(reqs)}</span>
          <span class="text-muted text-xs">requests</span>
        </div>
      `;
    }

    // 2. Position Floating Tooltip relative to chartViewport with strict coordinate clamping
    if (chartTooltip && chartViewport) {
      document.getElementById('tooltip-date').textContent = item.date;
      document.getElementById('tooltip-total').textContent = formatNumber(total);
      document.getElementById('tooltip-prompt').textContent = formatNumber(prompt);
      document.getElementById('tooltip-candidates').textContent = formatNumber(candidates);
      document.getElementById('tooltip-reqs').textContent = formatNumber(reqs);

      chartTooltip.classList.add('visible');

      const viewportRect = chartViewport.getBoundingClientRect();
      const colRect = columnEl.getBoundingClientRect();

      // Tooltip is inside chartViewport, so offset relative to viewportRect
      const colCenterX = (colRect.left + colRect.width / 2) - viewportRect.left;
      const tooltipWidth = chartTooltip.offsetWidth || 155;
      const tooltipHeight = chartTooltip.offsetHeight || 85;

      // Strict horizontal clamp within viewport bounds
      const padding = 8;
      const minX = tooltipWidth / 2 + padding;
      const maxX = viewportRect.width - tooltipWidth / 2 - padding;
      const clampedX = Math.max(minX, Math.min(maxX, colCenterX));

      chartTooltip.style.left = `${clampedX}px`;

      // Smart vertical placement:
      // If there is enough room above the bar top, place above the bar
      const barTop = colRect.top - viewportRect.top;
      if (barTop > tooltipHeight + 14) {
        chartTooltip.style.top = `${Math.max(6, barTop - tooltipHeight - 6)}px`;
      } else {
        // Bar is tall: place at top edge smoothly
        chartTooltip.style.top = '8px';
      }
    }
  }

  function hideChartTooltip() {
    if (chartTooltip) {
      chartTooltip.classList.remove('visible');
    }
    const allCols = barsTrack ? barsTrack.querySelectorAll('.chart-column') : [];
    allCols.forEach(col => col.classList.remove('is-selected'));
    selectedColumnIndex = -1;
  }

  function resetInspector() {
    if (inspectorDate && inspectorData) {
      const tzInfo = getClientTimezoneInfo();
      const tzLabel = tzInfo.tz ? ` • ${tzInfo.tz}` : '';
      inspectorDate.textContent = `14-Day Daily Usage Trend${tzLabel}`;
      inspectorData.innerHTML = `
        <span class="text-xs text-muted">Hover or use arrow keys to inspect daily breakdown</span>
      `;
    }
  }

  // Pointer leave listener on chart card
  if (chartCard) {
    chartCard.addEventListener('pointerleave', () => {
      hideChartTooltip();
      resetInspector();
    });
  }

  // =========================================================================
  // Account Actions: Switch & Delete
  // =========================================================================


  async function saveModelRule(accountID, rule, shouldRefetch = true) {
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountID)}/models`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(rule)
      });
      if (res.ok) {
        if (shouldRefetch) {
          showToast('Model rule saved', 'success');
        }
      } else {
        const err = await res.json().catch(() => ({}));
        showToast(err.error?.message || 'Failed to save model rule', 'error');
      }
    } catch (e) {
      showToast(`Network error saving model rule: ${e.message}`, 'error');
    }
    if (shouldRefetch) {
      await fetchAccounts();
    }
  }

  async function handleToggleModelPriority(accountID, modelIDsCsv, nextActive, baseName) {
    const modelIDs = String(modelIDsCsv || '').split(',').map(s => s.trim()).filter(Boolean);
    if (!modelIDs.length) return;
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountID)}/models/select`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model_ids: modelIDs, active: Boolean(nextActive) })
      });
      if (!res.ok) {
        const errData = await res.json().catch(() => ({}));
        const errMsg = (typeof errData.error === 'string' ? errData.error : errData.error?.message) || `HTTP ${res.status}`;
        throw new Error(errMsg);
      }
      showToast(
        nextActive
          ? `Prioritized ${baseName || modelIDs[0]} on this account`
          : `Unpinned ${baseName || modelIDs[0]} (following bucket)`,
        'success'
      );
      await fetchAccounts();
    } catch (err) {
      showToast(`Failed to update model priority: ${err.message}`, 'error');
    }
  }

  async function handleSwitchAccount(accountID, category = 'all') {
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountID)}/select`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ category })
      });
      if (res.ok) {
        const what = category === 'all' ? 'Active proxy account' : `Active ${category} account`;
        showToast(`${what} switched to ${accountID.slice(0, 8)}`, 'success');
        await Promise.all([fetchStatus(), fetchAccounts()]);
      } else {
        const err = await res.json().catch(() => ({}));
        const msg = err.error?.message || 'Failed to switch account';
        showToast(msg, 'error');
      }
    } catch (e) {
      showToast(`Network error switching account: ${e.message}`, 'error');
    }
  }

  async function handleToggleCategoryMode(accountID, category, newMode) {
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountID)}/select`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ category, mode: newMode })
      });
      if (res.ok) {
        showToast(`${category} mode set to ${newMode.toUpperCase()}`, 'success');
        await Promise.all([fetchStatus(), fetchAccounts()]);
      } else {
        const err = await res.json().catch(() => ({}));
        showToast(err.error?.message || 'Failed to update category mode', 'error');
      }
    } catch (e) {
      showToast(`Network error updating mode: ${e.message}`, 'error');
    }
  }

  async function handleToggleCategoryExclusion(accountID, category, enabled) {
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountID)}/categories`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ category, enabled })
      });
      if (res.ok) {
        showToast(`${category} ${enabled ? 'enabled' : 'excluded'} for ${accountID.slice(0, 8)}`, 'info');
        await Promise.all([fetchStatus(), fetchAccounts()]);
      } else {
        const err = await res.json().catch(() => ({}));
        showToast(err.error?.message || 'Failed to update category exclusion', 'error');
      }
    } catch (e) {
      showToast(`Network error updating exclusion: ${e.message}`, 'error');
    }
  }

  async function handleDeleteAccount(accountID, email) {
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountID)}`, {
        method: 'DELETE'
      });
      if (res.ok) {
        const displayEmail = isPrivacyMode ? '[redacted@email.com]' : email;
        showToast(`Account ${displayEmail} removed from pool`, 'info');
        await Promise.all([fetchStatus(), fetchAccounts()]);
      } else {
        const err = await res.json().catch(() => ({}));
        showToast(err.error?.message || 'Failed to remove account', 'error');
      }
    } catch (e) {
      showToast(`Network error removing account: ${e.message}`, 'error');
    }
  }

  async function handleAddAccount() {
    const btn = document.getElementById('btn-add-account');
    if (btn) btn.disabled = true;

    try {
      const res = await fetch('/oauth/start', { method: 'POST' });
      const data = await res.json().catch(() => ({}));
      if (res.ok && data.auth_url) {
        showToast('Opening Google sign-in window...', 'info', 5000);
        const popup = window.open(data.auth_url, 'antigravity_oauth', 'width=600,height=700,status=no,toolbar=no');
        if (!popup || popup.closed || typeof popup.closed === 'undefined') {
          showToast('Popup blocked by browser. Please allow popups to complete Google sign-in.', 'warning', 8000);
        }
      } else if (res.ok) {
        showToast('OAuth flow initiated. Complete Google sign-in in your browser window.', 'info', 6000);
      } else {
        const errMsg = data.error?.detail || data.error?.message || 'Failed to initiate OAuth authorization';
        showToast(errMsg, 'error', 8000);
      }
    } catch (e) {
      showToast(`Error initiating OAuth flow: ${e.message}`, 'error');
    } finally {
      if (btn) setTimeout(() => { btn.disabled = false; }, 1000);
    }
  }

  // =========================================================================
  // Live Proxy Event Logs & Filters
  // =========================================================================

  const AVATAR_COLORS = [
    '#38bdf8', '#818cf8', '#c084fc', '#f472b6', '#34d399', '#fbbf24', '#fb923c'
  ];

  const pendingVerifications = new Map();
  const dismissedVerificationTimestamps = new Map();
  const lastVerificationToastAt = new Map();

  function isSafeHttpsUrl(raw) {
    if (typeof raw !== 'string') return false;
    const trimmed = raw.trim();
    if (!trimmed) return false;
    try {
      const parsed = new URL(trimmed);
      return parsed.protocol === 'https:' && Boolean(parsed.host);
    } catch (_) {
      return false;
    }
  }

  function extractVerificationInfo(event) {
    if (!event || event.type !== 'error' || !event.details || !event.details.validation_required) {
      return null;
    }
    const d = event.details;
    const acc = resolveAccount(event.account_id);
    const email = (d.account_email && String(d.account_email).trim()) || (acc && acc.email) || '';
    const validationUrl = isSafeHttpsUrl(d.validation_url) ? String(d.validation_url).trim() : '';
    const appealUrl = isSafeHttpsUrl(d.appeal_url) ? String(d.appeal_url).trim() : '';
    return {
      accountId: event.account_id || '',
      email,
      model: extractEventModel(event),
      reason: d.reason ? String(d.reason) : 'VALIDATION_REQUIRED',
      errorMessage: d.error_message ? String(d.error_message) : (event.message || 'Account verification required.'),
      errorId: d.error_id ? String(d.error_id) : '',
      validationUrl,
      validationUrlText: d.validation_url_text ? String(d.validation_url_text) : 'Verify Account',
      appealUrl,
      timestamp: event.timestamp || '',
    };
  }

  function showVerificationToast(info) {
    if (!toastContainer || !info) return;
    const toast = document.createElement('div');
    toast.className = 'toast toast-error';
    toast.setAttribute('role', 'alert');

    const who = info.email
      ? (isPrivacyMode ? '[redacted@email.com]' : info.email)
      : (info.accountId ? info.accountId.slice(0, 8) : 'pooled account');
    const actionHtml = info.validationUrl
      ? `<div><a class="toast-action-link" href="${escapeHtml(info.validationUrl)}" target="_blank" rel="noopener noreferrer">${escapeHtml(info.validationUrlText || 'Verify Account')} ↗</a></div>`
      : '';

    toast.innerHTML = `
      <div class="toast-message">
        <div><strong>Verification Required:</strong> ${escapeHtml(who)}${info.model ? ` (${escapeHtml(info.model)})` : ''}</div>
        ${actionHtml}
      </div>
      <button class="toast-close" aria-label="Dismiss notification">&times;</button>
    `;

    const closeBtn = toast.querySelector('.toast-close');
    const dismiss = () => {
      toast.style.opacity = '0';
      toast.style.transform = 'translateY(6px)';
      setTimeout(() => {
        if (toast.parentNode) toast.parentNode.removeChild(toast);
      }, 150);
    };
    if (closeBtn) closeBtn.addEventListener('click', dismiss);
    toastContainer.appendChild(toast);
    setTimeout(dismiss, 12000);
  }

  function renderVerificationBanner() {
    const banner = document.getElementById('verification-alert-banner');
    if (!banner) return;

    if (pendingVerifications.size === 0) {
      banner.classList.add('hidden');
      banner.innerHTML = '';
      return;
    }

    banner.classList.remove('hidden');
    const itemsHtml = [];
    for (const [key, item] of pendingVerifications.entries()) {
      const accountHtml = item.email
        ? `<span class="blurred-email">${escapeHtml(item.email)}</span>`
        : `<span>${escapeHtml(item.accountId ? item.accountId.slice(0, 8) : 'Unknown account')}</span>`;
      const modelHtml = item.model ? `<span class="model-badge">${escapeHtml(item.model)}</span>` : '';
      const errorIdHtml = item.errorId ? ` • Error ID: <span class="mono">${escapeHtml(item.errorId)}</span>` : '';
      const primaryActionHtml = item.validationUrl
        ? `
          <a class="btn btn-sm btn-primary" href="${escapeHtml(item.validationUrl)}" target="_blank" rel="noopener noreferrer">${escapeHtml(item.validationUrlText || 'Verify Account')} ↗</a>
          <button type="button" class="btn btn-sm btn-secondary" data-copy-url="${escapeHtml(item.validationUrl)}">Copy URL</button>
        `
        : `<a class="btn btn-sm btn-secondary" href="https://myaccount.google.com/age-verification" target="_blank" rel="noopener noreferrer">Google Verification ↗</a>`;
      const appealHtml = item.appealUrl
        ? `<a class="btn btn-sm btn-secondary" href="${escapeHtml(item.appealUrl)}" target="_blank" rel="noopener noreferrer">Appeal ↗</a>`
        : '';

      itemsHtml.push(`
        <div class="verification-banner-item" data-verify-key="${escapeHtml(key)}">
          <div class="verification-banner-info">
            <div class="verification-banner-title">
              <span>⚠ Verification Required</span>
              ${accountHtml}
              ${modelHtml}
            </div>
            <div class="verification-banner-meta">${escapeHtml(item.errorMessage)}${errorIdHtml}</div>
          </div>
          <div class="verification-banner-actions">
            ${primaryActionHtml}
            ${appealHtml}
            <button type="button" class="verification-banner-dismiss" data-dismiss-key="${escapeHtml(key)}" title="Dismiss alert" aria-label="Dismiss verification alert">&times;</button>
          </div>
        </div>
      `);
    }

    banner.innerHTML = itemsHtml.join('');

    banner.querySelectorAll('[data-copy-url]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const url = btn.getAttribute('data-copy-url') || '';
        if (url) copyToClipboard(url, 'Verification URL');
      });
    });

    banner.querySelectorAll('[data-dismiss-key]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const key = btn.getAttribute('data-dismiss-key') || '';
        const item = pendingVerifications.get(key);
        dismissedVerificationTimestamps.set(key, (item && item.timestamp) || new Date().toISOString());
        pendingVerifications.delete(key);
        renderVerificationBanner();
      });
    });
  }

  function handleVerificationStateFromEvent(event, isLive) {
    if (!event) return;
    const info = extractVerificationInfo(event);
    if (info) {
      const key = info.accountId || info.email || 'unknown';
      const dismissedTs = dismissedVerificationTimestamps.get(key);
      if (dismissedTs && info.timestamp && info.timestamp <= dismissedTs) {
        return;
      }
      pendingVerifications.set(key, info);
      renderVerificationBanner();
      if (isLive) {
        const now = Date.now();
        const prev = lastVerificationToastAt.get(key) || 0;
        if (now - prev >= 30000) {
          lastVerificationToastAt.set(key, now);
          showVerificationToast(info);
        }
      }
      return;
    }

    if ((event.type === 'tokens_captured' || event.type === 'request_success') && event.account_id) {
      if (pendingVerifications.has(event.account_id)) {
        pendingVerifications.delete(event.account_id);
        renderVerificationBanner();
      }
    }
  }

  function getAccountColor(accIdOrEmail) {
    if (!accIdOrEmail) return AVATAR_COLORS[0];
    let hash = 0;
    for (let i = 0; i < accIdOrEmail.length; i++) {
      hash = (hash << 5) - hash + accIdOrEmail.charCodeAt(i);
      hash |= 0;
    }
    return AVATAR_COLORS[Math.abs(hash) % AVATAR_COLORS.length];
  }

  function resolveAccount(accountId) {
    if (!accountId) return null;
    return rawAccountsData.find(a => a.id === accountId || a.id.startsWith(accountId) || (a.email && a.email.toLowerCase() === accountId.toLowerCase())) || null;
  }

  function renderAccountChip(accountId, message) {
    let acc = null;
    if (accountId) {
      acc = resolveAccount(accountId);
    }

    let email = acc ? acc.email : '';
    if (!email && message) {
      const m = message.match(EMAIL_REGEX);
      if (m && m[0]) email = m[0];
    }

    if (email) {
      const color = getAccountColor(email);
      const idTooltip = isPrivacyMode
        ? '[Protected in Privacy Mode]'
        : (acc ? `Account: ${escapeHtml(email)} (${escapeHtml(acc.id.slice(0, 8))})` : `Account: ${escapeHtml(email)}`);
      return `
        <span class="account-chip" title="${idTooltip}">
          <span class="account-avatar-dot" style="background: ${color}"></span>
          <span class="account-chip-email blurred-email">${escapeHtml(email)}</span>
        </span>
      `;
    }

    if (accountId) {
      const color = getAccountColor(accountId);
      return `
        <span class="account-chip" title="Account ID: ${escapeHtml(accountId)}">
          <span class="account-avatar-dot" style="background: ${color}"></span>
          <span class="account-chip-email">[${escapeHtml(accountId.slice(0, 8))}]</span>
        </span>
      `;
    }

    return '';
  }

  function formatCompactNum(n) {
    if (n === null || n === undefined || isNaN(n)) return '0';
    const num = Number(n);
    if (num < 1000) return String(num);
    if (num < 1000000) {
      const val = (num / 1000).toFixed(1).replace(/\.0$/, '');
      return val + 'k';
    }
    const val = (num / 1000000).toFixed(2).replace(/\.00$/, '');
    return val + 'M';
  }

  function extractEventTokens(event) {
    const d = event.details || {};
    let total = d.total_tokens;
    let prompt = d.prompt_tokens;
    let candidates = d.candidates_tokens;
    let cached = d.cached_content_tokens;
    let thoughts = d.thoughts_tokens;

    // Fallback regex parsing from event.message if details not populated
    if (total === undefined && event.message) {
      const totalMatch = event.message.match(/total:\s*(\d+)/i);
      if (totalMatch) total = parseInt(totalMatch[1], 10);
      const promptMatch = event.message.match(/prompt:\s*(\d+)/i);
      if (promptMatch) prompt = parseInt(promptMatch[1], 10);
      const candMatch = event.message.match(/candidates:\s*(\d+)/i);
      if (candMatch) candidates = parseInt(candMatch[1], 10);
      const cachedMatch = event.message.match(/cached:\s*(\d+)/i);
      if (cachedMatch) cached = parseInt(cachedMatch[1], 10);
      const thoughtsMatch = event.message.match(/thoughts:\s*(\d+)/i);
      if (thoughtsMatch) thoughts = parseInt(thoughtsMatch[1], 10);
    }

    return {
      total: total !== undefined ? Number(total) : 0,
      prompt: prompt !== undefined ? Number(prompt) : 0,
      candidates: candidates !== undefined ? Number(candidates) : 0,
      cached: cached !== undefined ? Number(cached) : 0,
      thoughts: thoughts !== undefined ? Number(thoughts) : 0,
    };
  }

  function extractEventModel(event) {
    if (event.details) {
      if (event.details.model_version) return event.details.model_version;
      if (event.details.requested_model) return event.details.requested_model;
    }
    if (event.message) {
      const match = event.message.match(/\[([a-zA-Z0-9\._-]+)\]/);
      if (match) {
        const val = match[1];
        if (!/^[a-f0-9]{8}$/i.test(val)) {
          return val;
        }
      }
    }
    return '';
  }

  function extractEventReasoning(event) {
    const d = event && event.details ? event.details : null;
    if (!d) return '';
    if (d.reasoning_mode) return String(d.reasoning_mode);
    if (d.thinking_level) return String(d.thinking_level);
    if (typeof d.thinking_budget === 'number') {
      if (d.thinking_budget < 0) return 'auto';
      if (d.thinking_budget === 0) return 'off';
      return `budget:${d.thinking_budget}`;
    }
    if (d.include_thoughts) return 'THINKING';
    return '';
  }

  function formatReasoningBadgeLabel(mode) {
    const upper = String(mode).toUpperCase();
    if (upper === 'MEDIUM') return 'MED';
    if (upper === 'MINIMAL') return 'MIN';
    if (upper === 'THINKING') return 'THINK';
    if (upper.startsWith('BUDGET:')) {
      const n = parseInt(upper.slice(7), 10);
      if (!isNaN(n)) {
        return n >= 1024 && n % 1024 === 0 ? `${n / 1024}k` : `${n}t`;
      }
    }
    return upper;
  }

  function reasoningTierClass(mode) {
    const lower = String(mode).toLowerCase();
    if (lower === 'xhigh') return 'reasoning-xhigh';
    if (lower === 'high') return 'reasoning-high';
    if (lower === 'medium' || lower === 'med') return 'reasoning-medium';
    if (lower === 'low') return 'reasoning-low';
    if (lower === 'minimal') return 'reasoning-minimal';
    if (lower === 'off') return 'reasoning-off';
    if (lower === 'auto') return 'reasoning-auto';
    if (lower === 'thinking') return 'reasoning-thinking';
    if (lower.startsWith('budget:')) return 'reasoning-budget';
    return '';
  }

  function renderReasoningBadge(reasoning) {
    if (!reasoning) return '';
    const label = formatReasoningBadgeLabel(reasoning);
    const tierCls = reasoningTierClass(reasoning);
    return `<span class="reasoning-badge ${tierCls}" title="Reasoning mode: ${escapeHtml(reasoning)}">${escapeHtml(label)}</span>`;
  }

  function shortConvId(convId) {
    if (!convId) return '';
    if (convId.startsWith('c-')) return convId;
    return convId.length > 10 ? convId.slice(0, 8) : convId;
  }

  function renderConversationChip(event) {
    const d = event && event.details ? event.details : null;
    if (!d || !d.conversation_id) return '';
    const convId = String(d.conversation_id);
    const source = d.conversation_source ? String(d.conversation_source) : 'unknown';
    const color = getAccountColor(convId);
    const isFiltered = logsSearchQuery && logsSearchQuery.trim().toLowerCase() === convId.toLowerCase();
    const label = shortConvId(convId);
    return `<button type="button" class="conversation-chip${isFiltered ? ' is-filtered' : ''}" data-conv-id="${escapeHtml(convId)}" title="Conversation ${escapeHtml(convId)} (${escapeHtml(source)}) — click to filter"><span class="conv-dot" style="background:${color}"></span>${escapeHtml(label)}</button>`;
  }

  function matchesSearch(event, query) {
    if (!query) return true;
    const q = query.toLowerCase();
    if (event.type && event.type.toLowerCase().includes(q)) return true;
    if (event.account_id && event.account_id.toLowerCase().includes(q)) return true;
    if (event.message && event.message.toLowerCase().includes(q)) return true;
    const acc = resolveAccount(event.account_id);
    if (acc && acc.email && acc.email.toLowerCase().includes(q)) return true;
    if (event.details) {
      for (const key of Object.keys(event.details)) {
        if (key === 'conversation_snippet' && isPrivacyMode) continue;
        const val = String(event.details[key]).toLowerCase();
        if (val.includes(q)) return true;
      }
    }
    return false;
  }

  function updatePauseButtonUI() {
    const btn = document.getElementById('btn-pause-logs');
    const icon = document.getElementById('pause-logs-icon');
    const text = document.getElementById('pause-logs-text');
    if (!btn || !icon || !text) return;

    if (isStreamPaused) {
      btn.classList.add('btn-warning');
      icon.textContent = '▶';
      text.textContent = pausedNewCount > 0 ? `Resume (${pausedNewCount})` : 'Resume';
      btn.title = 'Resume live event stream';
    } else {
      btn.classList.remove('btn-warning');
      icon.textContent = '⏸';
      text.textContent = 'Pause';
      btn.title = 'Pause live event stream';
    }
  }

  function updateLogsCountBadge() {
    const badge = document.getElementById('logs-count-badge');
    if (!badge) return;
    badge.textContent = `${allEvents.length} event${allEvents.length === 1 ? '' : 's'}`;
  }

  function appendLog(event) {
    if (!event) return;
    allEvents.push(event);

    // Keep buffer capped at 300 events
    if (allEvents.length > 300) {
      allEvents.shift();
    }

    if (isStreamPaused) {
      pausedNewCount++;
      updatePauseButtonUI();
      updateLogsCountBadge();
      return;
    }

    renderLogEntry(event);
  }

  function renderLogEntry(event) {
    if (!logsContainer) return;

    if (!matchesFilter(event, currentLogFilter) || !matchesSearch(event, logsSearchQuery)) {
      return;
    }

    const entry = document.createElement('div');
    entry.className = 'log-entry';
    entry.tabIndex = 0;
    entry.setAttribute('role', 'button');
    entry.setAttribute('aria-expanded', 'false');

    let pillClass = 'pill-info';
    let pillText = (event.type || 'INFO').toUpperCase();

    switch (event.type) {
      case 'failover_429':
        pillClass = 'pill-failover';
        pillText = 'FAILOVER 429';
        break;
      case 'quota_exhausted':
        pillClass = 'pill-exhausted';
        pillText = 'QUOTA EXHAUSTED';
        break;
      case 'quota_restored':
        pillClass = 'pill-restored';
        pillText = 'QUOTA RESTORED';
        break;
      case 'account_switched':
        pillClass = 'pill-switched';
        pillText = 'SWITCH';
        break;
      case 'tokens_captured':
        pillClass = 'pill-tokens';
        pillText = 'TOKENS';
        break;
      case 'model_fallback':
        pillClass = 'pill-fallback';
        pillText = 'MODEL FALLBACK';
        break;
      case 'error':
        if (event.details && event.details.validation_required) {
          pillClass = 'pill-verify';
          pillText = 'VERIFY REQUIRED';
        } else {
          pillClass = 'pill-error';
          pillText = event.details && event.details.status_code ? `HTTP ${event.details.status_code}` : 'ERROR';
        }
        break;
    }

    const timeStr = formatTimeOnly(event.timestamp);
    const accountChipHtml = renderAccountChip(event.account_id, event.message);
    const modelName = extractEventModel(event);
    const modelBadgeHtml = modelName ? `<span class="model-badge">${escapeHtml(modelName)}</span>` : '';
    const reasoningMode = extractEventReasoning(event);
    const reasoningBadgeHtml = renderReasoningBadge(reasoningMode);
    const convChipHtml = renderConversationChip(event);

    let bodyContentHtml = '';

    if (event.type === 'tokens_captured') {
      const tokens = extractEventTokens(event);
      bodyContentHtml = `
        <div class="metric-pills">
          <span class="metric-pill metric-total" title="${tokens.total.toLocaleString()} total tokens">${formatCompactNum(tokens.total)} total</span>
          ${tokens.cached > 0 ? `<span class="metric-pill metric-cached" title="${tokens.cached.toLocaleString()} cached tokens">${formatCompactNum(tokens.cached)} cached</span>` : ''}
          <span class="metric-pill metric-prompt" title="${tokens.prompt.toLocaleString()} prompt tokens">${formatCompactNum(tokens.prompt)} in</span>
          <span class="metric-pill metric-candidates" title="${tokens.candidates.toLocaleString()} candidate tokens">${formatCompactNum(tokens.candidates)} out</span>
          ${tokens.thoughts > 0 ? `<span class="metric-pill metric-thoughts" title="${tokens.thoughts.toLocaleString()} thoughts tokens">${formatCompactNum(tokens.thoughts)} thoughts</span>` : ''}
        </div>
      `;
    } else {
      let displayMsg = event.message || '';
      const verifyUrl = event.details && isSafeHttpsUrl(event.details.validation_url) ? String(event.details.validation_url).trim() : '';
      const verifyText = (event.details && event.details.validation_url_text) ? String(event.details.validation_url_text) : 'Verify Account';
      const verifyLinkHtml = verifyUrl
        ? `<a class="log-verify-link" href="${escapeHtml(verifyUrl)}" target="_blank" rel="noopener noreferrer">${escapeHtml(verifyText)} ↗</a>`
        : '';
      bodyContentHtml = `<span class="log-message">${formatLogMessage(displayMsg)}</span>${verifyLinkHtml}`;
    }

    entry.innerHTML = `
      <div class="log-entry-main">
        <span class="log-time">${escapeHtml(timeStr)}</span>
        <span class="log-pill ${pillClass}">${escapeHtml(pillText)}</span>
        ${accountChipHtml}
        ${modelBadgeHtml}
        ${reasoningBadgeHtml}
        ${convChipHtml}
        ${bodyContentHtml}
      </div>
    `;

    const convChipBtn = entry.querySelector('.conversation-chip');
    if (convChipBtn) {
      convChipBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        const convId = convChipBtn.getAttribute('data-conv-id') || '';
        const searchInput = document.getElementById('logs-search-input');
        const nextQuery = (logsSearchQuery.trim().toLowerCase() === convId.toLowerCase()) ? '' : convId;
        logsSearchQuery = nextQuery;
        if (searchInput) {
          searchInput.value = nextQuery;
        }
        reapplyLogFilter();
      });
    }

    // Click to toggle expandable drawer
    entry.addEventListener('click', (e) => {
      if (e.target && e.target.closest && e.target.closest('a, .drawer-btn-copy, .drawer-btn-copy-url')) return;

      const existingDrawer = entry.querySelector('.log-entry-drawer');
      if (existingDrawer) {
        existingDrawer.remove();
        entry.classList.remove('is-expanded');
        entry.setAttribute('aria-expanded', 'false');
        return;
      }

      entry.classList.add('is-expanded');
      entry.setAttribute('aria-expanded', 'true');

      const drawer = document.createElement('div');
      drawer.className = 'log-entry-drawer';

      let drawerContent = '';
      if (event.type === 'tokens_captured') {
        const tokens = extractEventTokens(event);
        const d = event.details || {};
        const reqModel = d.requested_model ? (d.original_model && d.original_model !== d.requested_model ? `${d.requested_model} (from ${d.original_model})` : d.requested_model) : '';
        const convDisplay = d.conversation_id ? `${d.conversation_id}${d.conversation_source ? ` (${d.conversation_source})` : ''}` : '';
        const trajDisplay = d.trajectory_id ? `${d.trajectory_id}${d.request_type ? ` (${d.request_type})` : ''}` : (d.request_type || '');
        drawerContent = `
          <div class="drawer-metrics-grid">
            <div class="drawer-metric-item">
              <span class="drawer-metric-label">Total Tokens</span>
              <span class="drawer-metric-val">${tokens.total.toLocaleString()}</span>
            </div>
            <div class="drawer-metric-item">
              <span class="drawer-metric-label">Prompt (In)</span>
              <span class="drawer-metric-val">${tokens.prompt.toLocaleString()}</span>
            </div>
            <div class="drawer-metric-item">
              <span class="drawer-metric-label">Candidates (Out)</span>
              <span class="drawer-metric-val">${tokens.candidates.toLocaleString()}</span>
            </div>
            <div class="drawer-metric-item">
              <span class="drawer-metric-label">Cached Tokens</span>
              <span class="drawer-metric-val">${tokens.cached.toLocaleString()}</span>
            </div>
            <div class="drawer-metric-item">
              <span class="drawer-metric-label">Thoughts Tokens</span>
              <span class="drawer-metric-val">${tokens.thoughts.toLocaleString()}</span>
            </div>
            ${reqModel ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Requested Model</span><span class="drawer-metric-val">${escapeHtml(reqModel)}</span></div>` : ''}
            ${reasoningMode ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Reasoning Mode</span><span class="drawer-metric-val">${escapeHtml(reasoningMode)}</span></div>` : ''}
            ${convDisplay ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Conversation</span><span class="drawer-metric-val">${escapeHtml(convDisplay)}</span></div>` : ''}
            ${trajDisplay ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Trajectory</span><span class="drawer-metric-val">${escapeHtml(trajDisplay)}</span></div>` : ''}
            ${d.conversation_snippet ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Opening Prompt</span><span class="drawer-metric-val blurred-snippet">${escapeHtml(d.conversation_snippet)}</span></div>` : ''}
          </div>
        `;
      } else if (event.type === 'error' && event.details && (event.details.status_code || event.details.validation_required || event.details.reason)) {
        const ed = event.details;
        const safeValUrl = isSafeHttpsUrl(ed.validation_url) ? String(ed.validation_url).trim() : '';
        const safeAppealUrl = isSafeHttpsUrl(ed.appeal_url) ? String(ed.appeal_url).trim() : '';
        drawerContent = `
          <div class="drawer-message">${formatLogMessage(event.message || '')}</div>
          <div class="drawer-metrics-grid">
            ${ed.status_code ? `<div class="drawer-metric-item"><span class="drawer-metric-label">HTTP Status</span><span class="drawer-metric-val">${escapeHtml(String(ed.status_code))}</span></div>` : ''}
            ${ed.reason ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Reason</span><span class="drawer-metric-val">${escapeHtml(String(ed.reason))}</span></div>` : ''}
            ${ed.account_email ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Account</span><span class="drawer-metric-val blurred-email">${escapeHtml(String(ed.account_email))}</span></div>` : ''}
            ${ed.requested_model ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Model</span><span class="drawer-metric-val">${escapeHtml(String(ed.requested_model))}</span></div>` : ''}
            ${ed.error_id ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Error ID</span><span class="drawer-metric-val mono">${escapeHtml(String(ed.error_id))}</span></div>` : ''}
            ${safeValUrl ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Verification Link</span><span class="drawer-metric-val"><a class="log-verify-link" href="${escapeHtml(safeValUrl)}" target="_blank" rel="noopener noreferrer">${escapeHtml(ed.validation_url_text || 'Verify Account')} ↗</a> <button type="button" class="drawer-btn-copy drawer-btn-copy-url" data-copy-url="${escapeHtml(safeValUrl)}">Copy URL</button></span></div>` : ''}
            ${safeAppealUrl ? `<div class="drawer-metric-item"><span class="drawer-metric-label">Appeal Link</span><span class="drawer-metric-val"><a class="log-verify-link" href="${escapeHtml(safeAppealUrl)}" target="_blank" rel="noopener noreferrer">Appeal ↗</a></span></div>` : ''}
          </div>
        `;
      } else {
        drawerContent = `<div class="drawer-message">${formatLogMessage(event.message || '')}</div>`;
      }

      const d = event.timestamp ? new Date(event.timestamp) : null;
      const isoTime = d ? (isNaN(d.getTime()) ? String(event.timestamp || '') : d.toISOString()) : '';
      const accDetail = event.account_id ? ` • Account ID: ${escapeHtml(event.account_id)}` : '';
      const pathDetail = event.details && event.details.request_path ? ` • Path: ${escapeHtml(event.details.request_path)}` : '';

      drawer.innerHTML = `
        ${drawerContent}
        <div class="drawer-footer">
          <span>${escapeHtml(isoTime)}${accDetail}${pathDetail}</span>
          <button class="drawer-btn-copy" type="button" title="Copy raw event JSON">Copy JSON</button>
        </div>
      `;

      const copyBtn = drawer.querySelector('.drawer-btn-copy:not(.drawer-btn-copy-url)');
      if (copyBtn) {
        copyBtn.addEventListener('click', (ce) => {
          ce.stopPropagation();
          const raw = JSON.stringify(event, null, 2);
          const jsonStr = isPrivacyMode ? redactEmails(raw) : raw;
          copyToClipboard(jsonStr, 'Event JSON');
        });
      }

      const copyUrlBtn = drawer.querySelector('.drawer-btn-copy-url');
      if (copyUrlBtn) {
        copyUrlBtn.addEventListener('click', (ce) => {
          ce.stopPropagation();
          const url = copyUrlBtn.getAttribute('data-copy-url') || '';
          if (url) copyToClipboard(url, 'Verification URL');
        });
      }

      entry.appendChild(drawer);
    });

    logsContainer.appendChild(entry);

    // Trim DOM elements to 200 max
    while (logsContainer.children.length > 200) {
      logsContainer.removeChild(logsContainer.firstChild);
    }

    // Update floating Jump to latest button and auto-scroll
    const btnJumpLatest = document.getElementById('btn-jump-latest');
    if (isUserScrolledUp) {
      if (btnJumpLatest) btnJumpLatest.classList.remove('hidden');
    } else {
      if (btnJumpLatest) btnJumpLatest.classList.add('hidden');
      logsContainer.scrollTop = logsContainer.scrollHeight;
    }

    updateLogsCountBadge();
  }

  function matchesFilter(event, filter) {
    if (filter === 'all') return true;
    if (filter === 'failover' && (event.type === 'failover_429' || event.type === 'model_fallback')) return true;
    if (filter === 'quota' && (event.type === 'quota_exhausted' || event.type === 'quota_restored')) return true;
    if (filter === 'tokens' && event.type === 'tokens_captured') return true;
    if (filter === 'error' && event.type === 'error') return true;
    return false;
  }

  function reapplyLogFilter() {
    if (!logsContainer) return;
    logsContainer.innerHTML = '';
    allEvents.forEach(evt => renderLogEntry(evt));
    updateLogsCountBadge();
    const btnJumpLatest = document.getElementById('btn-jump-latest');
    if (btnJumpLatest) btnJumpLatest.classList.add('hidden');
    isUserScrolledUp = false;
    logsContainer.scrollTop = logsContainer.scrollHeight;
  }

  // =========================================================================
  // Server-Sent Events (SSE) Real-Time Stream
  // =========================================================================

  function setupSSE() {
    if (eventSource) {
      eventSource.close();
    }

    const badge = document.getElementById('connection-badge');
    const badgeText = document.getElementById('connection-status-text');
    const badgeDot = document.getElementById('connection-dot');

    try {
      eventSource = new EventSource('/api/events');

      eventSource.onopen = function () {
        if (badge && badgeText && badgeDot) {
          badge.className = 'badge badge-success';
          badgeDot.className = 'status-dot status-dot-success';
          badgeText.textContent = 'Connected';
        }
      };

      eventSource.onerror = function () {
        if (badge && badgeText && badgeDot) {
          badge.className = 'badge badge-warning';
          badgeDot.className = 'status-dot status-dot-warning';
          badgeText.textContent = 'Reconnecting...';
        }
      };

      const seenEventKeys = new Set();
      const eventKey = (evt) => (evt && evt.id > 0)
        ? `id:${evt.id}`
        : `${evt?.timestamp || ''}|${evt?.type || ''}|${evt?.account_id || ''}|${evt?.message || ''}`;

      let sseRefreshTimer = null;
      let pendingStatusAccounts = false;
      let pendingMetrics = false;
      let pendingConfig = false;
      const scheduleSSERefresh = () => {
        if (sseRefreshTimer) clearTimeout(sseRefreshTimer);
        sseRefreshTimer = setTimeout(() => {
          if (pendingStatusAccounts) {
            fetchStatus();
            fetchAccounts();
            pendingStatusAccounts = false;
          }
          if (pendingMetrics) {
            fetchMetrics();
            pendingMetrics = false;
          }
          if (pendingConfig) {
            fetchConfig();
            pendingConfig = false;
          }
        }, 250);
      };

      eventSource.addEventListener('history', function (e) {
        try {
          const event = JSON.parse(e.data);
          const key = eventKey(event);
          if (seenEventKeys.has(key)) return;
          seenEventKeys.add(key);
          appendLog(event);
          handleVerificationStateFromEvent(event, false);
        } catch (err) {
          console.warn('Failed to parse SSE history payload:', err);
        }
      });

      eventSource.onmessage = function (e) {
        try {
          const event = JSON.parse(e.data);
          const key = eventKey(event);
          if (seenEventKeys.has(key)) return;
          seenEventKeys.add(key);
          appendLog(event);
          handleVerificationStateFromEvent(event, true);

          if (
            event.type === 'account_switched' ||
            event.type === 'failover_429' ||
            event.type === 'quota_restored' ||
            event.type === 'quota_exhausted'
          ) {
            pendingStatusAccounts = true;
            scheduleSSERefresh();
          } else if (event.type === 'tokens_captured') {
            pendingMetrics = true;
            scheduleSSERefresh();
          } else if (event.type === 'model_fallback') {
            pendingConfig = true;
            scheduleSSERefresh();
          }
        } catch (err) {
          console.warn('Failed to parse SSE payload:', err);
        }
      };
    } catch (e) {
      console.warn('EventSource initialization failed:', e);
    }
  }

  // =========================================================================
  // Event Listeners & Boot
  // =========================================================================

  function initListeners() {
    // Cross-card Pool Circuit Hover Sync
    if (accountsGrid) {
      accountsGrid.addEventListener('mouseover', (e) => {
        const bucket = e.target.closest('.quota-group[data-in-pool="true"]');
        if (!bucket) return;
        const catKey = bucket.dataset.categoryGroup;
        if (!catKey) return;
        accountsGrid.querySelectorAll(`.quota-group[data-category-group="${catKey}"][data-in-pool="true"]`).forEach(el => {
          el.classList.add('pool-circuit-active');
        });
        const svg = document.getElementById('pool-circuit-canvas');
        if (svg) {
          svg.querySelectorAll(`.circuit-path[data-category="${catKey}"], .circuit-dot[data-category="${catKey}"]`).forEach(el => {
            el.classList.add('active');
          });
        }
      });

      accountsGrid.addEventListener('mouseout', (e) => {
        const bucket = e.target.closest('.quota-group[data-in-pool="true"]');
        if (!bucket) return;
        if (e.relatedTarget && bucket.contains(e.relatedTarget)) return;
        const catKey = bucket.dataset.categoryGroup;
        if (!catKey) return;
        accountsGrid.querySelectorAll(`.quota-group[data-category-group="${catKey}"][data-in-pool="true"]`).forEach(el => {
          el.classList.remove('pool-circuit-active');
        });
        const svg = document.getElementById('pool-circuit-canvas');
        if (svg) {
          svg.querySelectorAll(`.circuit-path[data-category="${catKey}"], .circuit-dot[data-category="${catKey}"]`).forEach(el => {
            el.classList.remove('active');
          });
        }
      });
    }

    window.addEventListener('resize', () => {
      requestAnimationFrame(() => drawPoolCircuits());
    });

    // Fallback modal setup
    setupFallbackPopoverEvents();

    // Refresh models button with account refetch
    if (btnRefreshModels) {
      btnRefreshModels.addEventListener('click', async () => {
        await fetchModels();
        await fetchAccounts();
        showToast('AI models refreshed from Antigravity', 'info', 2000);
      });
    }

    // Sync / Refresh Quotas button
    const btnRefresh = document.getElementById('btn-refresh');
    const refreshIcon = document.getElementById('refresh-icon');

    const triggerRefresh = async () => {
      if (refreshIcon) {
        refreshIcon.style.transition = 'transform 0.5s ease-in-out';
        refreshIcon.style.transform = 'rotate(360deg)';
      }
      try {
        const res = await fetch('/api/quota/refresh', { method: 'POST' });
        if (res.ok) {
          const refreshedAccounts = await res.json();
          if (Array.isArray(refreshedAccounts)) {
            rawAccountsData = refreshedAccounts;
            renderAccountsGrid();
            renderCategoryRouteChips();
          }
        }
        updateLastPollTime();
        showToast('Quota refresh complete', 'info', 2000);
      } catch (e) {
        showToast(`Quota refresh failed: ${e.message}`, 'error');
      } finally {
        setTimeout(() => {
          if (refreshIcon) {
            refreshIcon.style.transition = 'none';
            refreshIcon.style.transform = 'rotate(0deg)';
          }
        }, 500);
      }
      await Promise.all([fetchStatus(), fetchMetrics(), fetchModels().then(() => fetchAccounts())]);
    };

    if (btnRefresh) {
      btnRefresh.addEventListener('click', triggerRefresh);
    }

    // Keyboard shortcut: Press R to refresh quotas
    window.addEventListener('keydown', (e) => {
      const tag = document.activeElement?.tagName;
      if ((e.key === 'r' || e.key === 'R') && !e.ctrlKey && !e.metaKey && !e.altKey && !['INPUT', 'TEXTAREA', 'SELECT'].includes(tag) && !document.activeElement?.isContentEditable) {
        e.preventDefault();
        triggerRefresh();
      }
    });

    // Add account button
    const btnAddAccount = document.getElementById('btn-add-account');
    if (btnAddAccount) {
      btnAddAccount.addEventListener('click', handleAddAccount);
    }

    // Listen for OAuth postMessage events from callback window
    window.addEventListener('message', (event) => {
      if (event.origin && !/^https?:\/\/(127\.0\.0\.1|localhost|\[::1\])(:\d+)?$/.test(event.origin)) {
        return;
      }
      if (event.data && event.data.type === 'oauth_success') {
        const emailLabel = isPrivacyMode ? redactEmails(event.data.email || '') : (event.data.email || '');
        showToast(`Account ${emailLabel} connected successfully!`, 'success');
        fetchModels().then(() => fetchAccounts());
        fetchStatus();
      } else if (event.data && event.data.type === 'oauth_error') {
        showToast(`OAuth authorization failed: ${event.data.error}`, 'error');
      }
    });

    // Search input for logs
    const logsSearchInput = document.getElementById('logs-search-input');
    if (logsSearchInput) {
      logsSearchInput.addEventListener('input', (e) => {
        logsSearchQuery = e.target.value.trim().toLowerCase();
        reapplyLogFilter();
      });
    }

    // Pause / Resume logs stream
    const btnPauseLogs = document.getElementById('btn-pause-logs');
    if (btnPauseLogs) {
      btnPauseLogs.addEventListener('click', () => {
        isStreamPaused = !isStreamPaused;
        if (!isStreamPaused) {
          pausedNewCount = 0;
          reapplyLogFilter();
        }
        updatePauseButtonUI();
      });
    }

    // Expand / Collapse console height
    const btnExpandLogs = document.getElementById('btn-expand-logs');
    if (btnExpandLogs && logsContainer) {
      btnExpandLogs.addEventListener('click', () => {
        isLogsExpanded = !isLogsExpanded;
        logsContainer.classList.toggle('is-expanded', isLogsExpanded);
        btnExpandLogs.setAttribute('aria-pressed', isLogsExpanded ? 'true' : 'false');
        const icon = document.getElementById('expand-logs-icon');
        if (icon) icon.textContent = isLogsExpanded ? '⤡' : '⤢';
        btnExpandLogs.title = isLogsExpanded ? 'Collapse Console Height' : 'Expand Console Height';
      });
    }

    // Floating Jump to latest button
    const btnJumpLatest = document.getElementById('btn-jump-latest');
    if (btnJumpLatest && logsContainer) {
      btnJumpLatest.addEventListener('click', () => {
        isUserScrolledUp = false;
        logsContainer.scrollTop = logsContainer.scrollHeight;
        btnJumpLatest.classList.add('hidden');
      });
    }

    // Clear logs button
    const btnClearLogs = document.getElementById('btn-clear-logs');
    if (btnClearLogs && logsContainer) {
      btnClearLogs.addEventListener('click', () => {
        allEvents = [];
        pausedNewCount = 0;
        updatePauseButtonUI();
        updateLogsCountBadge();
        logsContainer.innerHTML = `
          <div class="log-entry">
            <div class="log-entry-main">
              <span class="log-time">--:--:--</span>
              <span class="log-pill pill-info">SYSTEM</span>
              <span class="log-message text-muted">Logs cleared by user.</span>
            </div>
          </div>
        `;
        showToast('Console logs cleared', 'info', 2000);
      });
    }

    // Copy all logs button
    const btnCopyLogs = document.getElementById('btn-copy-logs');
    if (btnCopyLogs) {
      btnCopyLogs.addEventListener('click', () => {
        if (allEvents.length === 0) {
          showToast('No logs to copy', 'info', 2000);
          return;
        }
        const textLines = allEvents.map(evt => {
          const t = formatTimeOnly(evt.timestamp);
          const type = (evt.type || 'INFO').toUpperCase();
          const acc = resolveAccount(evt.account_id);
          let accStr = acc ? `[${acc.email}]` : (evt.account_id ? `[${evt.account_id.slice(0, 8)}]` : '');
          if (isPrivacyMode && accStr) {
            accStr = redactEmails(accStr);
          }
          const model = extractEventModel(evt);
          const modelStr = model ? `[${model}]` : '';
          const reasoning = extractEventReasoning(evt);
          const reasoningStr = reasoning ? `[${reasoning}]` : '';
          const convId = evt.details && evt.details.conversation_id ? shortConvId(String(evt.details.conversation_id)) : '';
          const convStr = convId ? `[${convId}]` : '';
          let msg = evt.message || '';
          if (isPrivacyMode) {
            msg = redactEmails(msg);
          }
          return `[${t}] [${type}] ${accStr} ${modelStr} ${reasoningStr} ${convStr} ${msg}`.replace(/\s+/g, ' ').trim();
        }).join('\n');
        copyToClipboard(textLines, isPrivacyMode ? 'Redacted proxy logs' : 'Proxy logs');
      });
    }

    // Privacy Mode Toggle Button
    const btnPrivacy = document.getElementById('btn-privacy');
    if (btnPrivacy) {
      btnPrivacy.addEventListener('click', togglePrivacyMode);
    }

    // Global keyboard shortcut: 'P' to toggle Privacy Mode
    document.addEventListener('keydown', (e) => {
      if (e.target && (e.target.tagName === 'INPUT' || e.target.tagName === 'TEXTAREA' || e.target.tagName === 'SELECT' || e.target.isContentEditable)) {
        return;
      }
      if ((e.key === 'p' || e.key === 'P') && !e.ctrlKey && !e.altKey && !e.metaKey) {
        e.preventDefault();
        togglePrivacyMode();
        renderCategoryRouteChips();
      }
    });

    // Global Fallback Policy Bar & Compact Models Toggle
    const btnConfigureFallback = document.getElementById('btn-configure-fallback');
    if (btnConfigureFallback) {
      btnConfigureFallback.addEventListener('click', (e) => {
        openFallbackPopover(e.currentTarget, '', '', null);
      });
    }

    const btnClearFallback = document.getElementById('btn-clear-fallback');
    if (btnClearFallback) {
      btnClearFallback.addEventListener('click', async () => {
        try {
          await saveFallbackPolicy(currentAppConfig.model_primary, currentAppConfig.model_secondary, false);
        } catch (err) {
          showToast(err.message, 'error');
        }
      });
    }

    const btnToggleCompact = document.getElementById('btn-toggle-compact-models');
    if (btnToggleCompact && accountsGrid) {
      btnToggleCompact.addEventListener('click', () => {
        const isCompact = accountsGrid.classList.toggle('is-compact-models');
        btnToggleCompact.setAttribute('aria-pressed', isCompact ? 'true' : 'false');
        btnToggleCompact.textContent = isCompact ? 'Expand Models' : 'Compact Models';
        requestAnimationFrame(() => drawPoolCircuits());
      });
    }

    if (accountsGrid && typeof ResizeObserver !== 'undefined') {
      const gridObserver = new ResizeObserver(() => {
        requestAnimationFrame(() => drawPoolCircuits());
      });
      gridObserver.observe(accountsGrid);
    }

    // Log scroll detection (pause auto-scroll when user inspects history)
    if (logsContainer) {
      logsContainer.addEventListener('scroll', () => {
        const threshold = 30;
        const atBottom = logsContainer.scrollHeight - logsContainer.scrollTop - logsContainer.clientHeight < threshold;
        isUserScrolledUp = !atBottom;
        const btnJump = document.getElementById('btn-jump-latest');
        if (btnJump && atBottom) {
          btnJump.classList.add('hidden');
        }
      });
    }

    // Log filter buttons
    const filterButtons = document.querySelectorAll('.filter-btn');
    filterButtons.forEach(btn => {
      btn.addEventListener('click', () => {
        filterButtons.forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        currentLogFilter = btn.getAttribute('data-filter') || 'all';
        reapplyLogFilter();
      });
    });

    // Period selector buttons
    const periodButtons = document.querySelectorAll('#period-selector .tab-btn');
    periodButtons.forEach(btn => {
      btn.addEventListener('click', () => {
        periodButtons.forEach(b => {
          b.classList.remove('active');
          b.setAttribute('aria-selected', 'false');
        });
        btn.classList.add('active');
        btn.setAttribute('aria-selected', 'true');
        currentPeriod = btn.getAttribute('data-period') || 'lifetime';
        fetchMetrics();
      });
    });

    // Plan Value period selector, export, & editor drawer
    const valuePeriodButtons = document.querySelectorAll('#value-period-selector .tab-btn');
    valuePeriodButtons.forEach(btn => {
      btn.addEventListener('click', () => {
        valuePeriodButtons.forEach(b => {
          b.classList.remove('active');
          b.setAttribute('aria-selected', 'false');
        });
        btn.classList.add('active');
        btn.setAttribute('aria-selected', 'true');
        currentValuePeriod = btn.getAttribute('data-period') || 'week';
        fetchPlanValue();
      });
    });

    const btnExportCsv = document.getElementById('btn-export-value-csv');
    if (btnExportCsv) {
      btnExportCsv.addEventListener('click', () => triggerValueExport('csv'));
    }
    const btnExportJson = document.getElementById('btn-export-value-json');
    if (btnExportJson) {
      btnExportJson.addEventListener('click', () => triggerValueExport('json'));
    }
    const btnToggleSettings = document.getElementById('btn-toggle-value-settings');
    const drawer = document.getElementById('value-settings-drawer');
    if (btnToggleSettings && drawer) {
      btnToggleSettings.addEventListener('click', () => {
        const hidden = drawer.classList.toggle('hidden');
        btnToggleSettings.setAttribute('aria-expanded', hidden ? 'false' : 'true');
      });
    }
    const btnFixUnpriced = document.getElementById('btn-fix-unpriced');
    if (btnFixUnpriced && drawer) {
      btnFixUnpriced.addEventListener('click', () => {
        drawer.classList.remove('hidden');
        if (btnToggleSettings) btnToggleSettings.setAttribute('aria-expanded', 'true');
        const firstUnpriced = lastPlanValueReport?.pool_summary?.unpriced_models?.[0] || '';
        const patInput = document.getElementById('price-pattern');
        if (patInput && firstUnpriced) {
          patInput.value = firstUnpriced;
          patInput.focus();
        }
      });
    }

    const pricingForm = document.getElementById('form-pricing-override');
    if (pricingForm) {
      pricingForm.addEventListener('submit', async (e) => {
        e.preventDefault();
        const payload = {
          model_pattern: document.getElementById('price-pattern')?.value?.trim() || '',
          display_name: document.getElementById('price-display')?.value?.trim() || '',
          input_per_million: parseFloat(document.getElementById('price-input')?.value || '0'),
          cached_input_per_million: parseFloat(document.getElementById('price-cached')?.value || '0'),
          cache_write_per_million: parseFloat(document.getElementById('price-write')?.value || '0'),
          output_per_million: parseFloat(document.getElementById('price-output')?.value || '0')
        };
        try {
          const res = await fetch('/api/analytics/pricing', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload)
          });
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          showToast(`Saved pricing override for ${payload.model_pattern}`, 'success');
          await fetchPlanValue();
        } catch (err) {
          showToast(`Failed to save pricing: ${err.message}`, 'error');
        }
      });
    }

    const benchForm = document.getElementById('form-benchmark-override');
    if (benchForm) {
      benchForm.addEventListener('submit', async (e) => {
        e.preventDefault();
        const payload = {
          id: document.getElementById('bench-id')?.value?.trim() || '',
          provider: document.getElementById('bench-provider')?.value?.trim() || '',
          plan_name: document.getElementById('bench-plan')?.value?.trim() || '',
          monthly_cost_usd: parseFloat(document.getElementById('bench-cost')?.value || '0'),
          window_5h_api_usd: parseFloat(document.getElementById('bench-5h')?.value || '0'),
          weekly_api_usd: parseFloat(document.getElementById('bench-weekly')?.value || '0'),
          notes: document.getElementById('bench-notes')?.value?.trim() || ''
        };
        try {
          const res = await fetch('/api/analytics/benchmarks', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload)
          });
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          showToast(`Saved benchmark ${payload.plan_name}`, 'success');
          await fetchPlanValue();
        } catch (err) {
          showToast(`Failed to save benchmark: ${err.message}`, 'error');
        }
      });
    }
  }

  function updateLastPollTime() {
    const el = document.getElementById('last-poll-time');
    if (!el) return;
    const now = new Date();
    const hh = String(now.getHours()).padStart(2, '0');
    const mm = String(now.getMinutes()).padStart(2, '0');
    const ss = String(now.getSeconds()).padStart(2, '0');
    el.textContent = `Last synced ${hh}:${mm}:${ss} • Auto 30s`;
  }

  function renderFallbackPolicyBar() {
    const summaryEl = document.getElementById('fallback-policy-summary');
    const clearBtn = document.getElementById('btn-clear-fallback');
    if (!summaryEl) return;

    const enabled = Boolean(currentAppConfig?.fallback_secondary_enabled);
    const pri = currentAppConfig?.model_primary || '';
    const sec = currentAppConfig?.model_secondary || '';
    const strat = currentAppConfig?.fallback_strategy === 'account_first' ? 'Account-first' : 'Pool-first';

    if (enabled && pri && sec) {
      const candidates = getCandidateModels();
      const priName = candidates.find(m => m.id === pri)?.display_name || pri;
      const secName = candidates.find(m => m.id === sec)?.display_name || sec;
      summaryEl.innerHTML = `<strong>Global 429 Fallback:</strong> <code>${escapeHtml(priName)}</code> ↪ <code>${escapeHtml(secName)}</code> • ${strat}`;
      if (clearBtn) clearBtn.classList.remove('hidden');
    } else {
      summaryEl.innerHTML = '<strong>Global 429 Fallback:</strong> No 429 fallback active';
      if (clearBtn) clearBtn.classList.add('hidden');
    }
  }

  function renderCategoryRouteChips() {
    const container = document.getElementById('active-category-routes');
    if (!container) return;

    const cats = [
      { key: 'claude_gpt', label: 'Claude/GPT' },
      { key: 'gemini', label: 'Gemini' }
    ];

    const chips = cats.map(c => {
      const acc = (rawAccountsData || []).find(a => (a.active_categories || []).includes(c.key));
      if (!acc) return '';
      const email = isPrivacyMode ? '[redacted]' : acc.email;
      return `<span class="route-cat-chip"><span class="route-cat-chip-name">${c.label}:</span><span class="route-cat-chip-account${isPrivacyMode ? ' blurred-email' : ''}">${escapeHtml(email)}</span></span>`;
    }).filter(Boolean);

    (rawAccountsData || []).forEach(acc => {
      const pinCount = countAccountPinnedGroups(acc);
      if (pinCount > 0) {
        const email = isPrivacyMode ? '[redacted]' : acc.email;
        chips.push(`<span class="route-cat-chip route-cat-chip-pin"><span class="route-cat-chip-name">Pins (${pinCount}):</span><span class="route-cat-chip-account${isPrivacyMode ? ' blurred-email' : ''}">${escapeHtml(email)}</span></span>`);
      }
    });

    container.innerHTML = chips.join('');
  }

  // Application initialization
  document.addEventListener('DOMContentLoaded', async () => {
    updatePrivacyUI();
    initListeners();
    setupSSE();

    await Promise.all([fetchConfig(), fetchStatus(), fetchAccounts(), fetchModels().then(() => fetchAccounts())]);
    renderAccountsGrid();
    renderFallbackPolicyBar();
    renderCategoryRouteChips();
    fetchMetrics();
    fetchPlanValue();

    // Trigger one initial quota synchronization pass
    fetch('/api/quota/refresh', { method: 'POST' })
      .then(async (res) => {
        if (res.ok) {
          const refreshed = await res.json();
          if (Array.isArray(refreshed)) {
            rawAccountsData = refreshed;
            renderAccountsGrid();
            renderCategoryRouteChips();
          }
        }
        updateLastPollTime();
        await fetchStatus();
        fetchPlanValue();
      })
      .catch(() => {});

    // Live local ticker for quota cooldowns (ticks every 1s, zero network cost)
    setInterval(updateCooldownTimers, 1000);

    // Fallback sync polling every 30 seconds
    setInterval(() => {
      fetchStatus();
      fetchAccounts();
      fetchMetrics();
      fetchPlanValue();
    }, 30000);
  });

  // =========================================================================
  // Plan Value, Cap Calibration & Competitor Benchmarking
  // =========================================================================

  function formatUSD(val) {
    if (val === null || val === undefined || isNaN(val)) return '--';
    const n = Number(val);
    if (n > 0 && n < 0.01) return '$' + n.toFixed(4);
    return '$' + n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  }

  function formatMultiplier(val) {
    if (val === null || val === undefined || isNaN(val)) return '--';
    return Number(val).toFixed(1) + 'x';
  }

  function formatPlanBadge(tier, costUSD) {
    const t = String(tier || 'ai_pro').toLowerCase();
    let label = 'AI Pro';
    if (t === 'ai_ultra') label = 'AI Ultra';
    else if (t === 'free') label = 'Free';
    else if (t !== 'ai_pro') label = t;
    const cost = (costUSD === null || costUSD === undefined || isNaN(costUSD)) ? (t === 'free' ? 0 : 20) : Number(costUSD);
    return `${label} · $${cost % 1 === 0 ? cost.toFixed(0) : cost.toFixed(2)}/mo`;
  }

  function formatConfidenceBadge(conf) {
    const c = String(conf || 'none').toLowerCase();
    const cls = c === 'high' ? 'conf-high' : (c === 'medium' ? 'conf-medium' : (c === 'low' ? 'conf-low' : 'conf-none'));
    return `<span class="value-conf-badge ${cls}">${escapeHtml(c)}</span>`;
  }

  function triggerValueExport(format) {
    const url = `/api/analytics/export?period=${encodeURIComponent(currentValuePeriod)}&format=${encodeURIComponent(format)}`;
    if (typeof document !== 'undefined' && document.createElement && document.body && typeof document.body.appendChild === 'function') {
      const a = document.createElement('a');
      a.href = url;
      a.download = `antigravity-plan-value-${currentValuePeriod}.${format}`;
      document.body.appendChild(a);
      if (typeof a.click === 'function') a.click();
      if (typeof a.remove === 'function') a.remove();
    }
  }

  async function updateAccountPlan(accountId, planTier, monthlyCostUSD) {
    try {
      const res = await fetch(`/api/accounts/${encodeURIComponent(accountId)}/plan`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ plan_tier: planTier, monthly_cost_usd: monthlyCostUSD })
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      showToast(`Updated plan to ${formatPlanBadge(planTier, monthlyCostUSD)}`, 'success');
      await fetchAccounts();
      await fetchPlanValue();
    } catch (err) {
      showToast(`Failed to update plan: ${err.message}`, 'error');
      renderAccountsGrid();
    }
  }

  async function fetchPlanValue() {
    try {
      const res = await fetch(`/api/analytics/value?period=${encodeURIComponent(currentValuePeriod)}`);
      if (!res.ok) return;
      const report = await res.json();
      lastPlanValueReport = report;
      renderPlanValueReport(report);
    } catch (e) {
      console.warn('Failed to fetch plan value report:', e);
    }
  }

  function renderPlanValueReport(report) {
    if (!report) return;
    const pool = report.pool_summary || {};

    const realizedEl = document.getElementById('val-realized-usd');
    const realizedSub = document.getElementById('val-realized-sub');
    if (realizedEl) realizedEl.textContent = formatUSD(pool.realized_api_usd || 0);
    if (realizedSub) {
      const multStr = pool.realized_multiplier != null ? ` • ${formatMultiplier(pool.realized_multiplier)} realized` : '';
      const legacyStr = (pool.legacy_unpriced_requests || 0) > 0 ? ` • ${formatNumber(pool.legacy_unpriced_requests)} legacy reqs excl.` : '';
      realizedSub.textContent = `${formatNumber(pool.total_requests || 0)} reqs • ${formatCompactNumber(pool.total_tokens || 0)} tokens${multStr}${legacyStr}`;
    }

    const claudeEl = document.getElementById('val-claude-weekly');
    const claudeSub = document.getElementById('val-claude-sub');
    if (claudeEl) {
      claudeEl.innerHTML = pool.avg_claude_weekly_cap_usd != null
        ? `${escapeHtml(formatUSD(pool.avg_claude_weekly_cap_usd))}${formatConfidenceBadge(pool.claude_weekly_confidence)}`
        : '--';
    }
    if (claudeSub) {
      if ((pool.claude_observed_delta || 0) >= 0.01) {
        const spread = (pool.min_claude_weekly_cap_usd != null && pool.max_claude_weekly_cap_usd != null)
          ? ` • Seats ${formatUSD(pool.min_claude_weekly_cap_usd)}–${formatUSD(pool.max_claude_weekly_cap_usd)}`
          : '';
        claudeSub.textContent = `Observed Δ ${(pool.claude_observed_delta * 100).toFixed(1)}% • 5h: ${formatUSD(pool.avg_claude_5h_cap_usd)}${spread}`;
      } else {
        claudeSub.textContent = 'Collecting snapshots (need ≥1% quota delta)';
      }
    }

    const geminiEl = document.getElementById('val-gemini-weekly');
    const geminiSub = document.getElementById('val-gemini-sub');
    if (geminiEl) {
      geminiEl.innerHTML = pool.avg_gemini_weekly_cap_usd != null
        ? `${escapeHtml(formatUSD(pool.avg_gemini_weekly_cap_usd))}${formatConfidenceBadge(pool.gemini_weekly_confidence)}`
        : '--';
    }
    if (geminiSub) {
      if ((pool.gemini_observed_delta || 0) >= 0.01) {
        const spread = (pool.min_gemini_weekly_cap_usd != null && pool.max_gemini_weekly_cap_usd != null)
          ? ` • Seats ${formatUSD(pool.min_gemini_weekly_cap_usd)}–${formatUSD(pool.max_gemini_weekly_cap_usd)}`
          : '';
        geminiSub.textContent = `Observed Δ ${(pool.gemini_observed_delta * 100).toFixed(1)}% • 5h: ${formatUSD(pool.avg_gemini_5h_cap_usd)}${spread}`;
      } else {
        geminiSub.textContent = 'Collecting snapshots (need ≥1% quota delta)';
      }
    }

    const multEl = document.getElementById('val-combined-mult');
    const multSub = document.getElementById('val-combined-sub');
    if (multEl) multEl.textContent = formatMultiplier(pool.combined_value_multiplier);
    if (multSub) {
      const cachePct = ((pool.cache_hit_rate || 0) * 100).toFixed(1);
      const estMo = pool.avg_combined_monthly_cap_usd != null ? `≈ ${formatUSD(pool.avg_combined_monthly_cap_usd)}/mo • ` : '';
      multSub.textContent = `${estMo}Cache hit: ${cachePct}%`;
    }

    // Unpriced warning banner
    const unpricedBanner = document.getElementById('value-unpriced-banner');
    const unpricedText = document.getElementById('value-unpriced-text');
    const unpriced = Array.isArray(pool.unpriced_models) ? pool.unpriced_models : [];
    if (unpricedBanner && unpricedText) {
      if (unpriced.length > 0) {
        unpricedBanner.classList.remove('hidden');
        unpricedText.textContent = `Unpriced models excluded from USD total: ${unpriced.join(', ')}`;
      } else {
        unpricedBanner.classList.add('hidden');
      }
    }

    // Competitor Benchmarks Table
    const benchBody = document.getElementById('value-benchmarks-body');
    if (benchBody) {
      const rows = Array.isArray(report.benchmarks) ? report.benchmarks : [];
      const maxVal = Math.max(1, ...rows.map(r => Number(r.value_per_dollar || 0)));
      benchBody.innerHTML = rows.map(b => {
        const mult = Number(b.value_per_dollar || 0);
        const barPct = Math.min(100, Math.round((mult / maxVal) * 100));
        const confHtml = b.is_measured ? formatConfidenceBadge(b.confidence) : '';
        const actionHtml = b.is_measured
          ? '<span class="badge badge-info">Live</span>'
          : `<button type="button" class="btn btn-sm btn-secondary btn-edit-benchmark" data-id="${escapeHtml(b.id)}">Edit</button>`;
        return `
          <tr class="${b.is_measured ? 'is-measured-row' : ''}">
            <td>${escapeHtml(b.plan_name)}${confHtml}</td>
            <td class="num">${escapeHtml(formatUSD(b.monthly_cost_usd))}</td>
            <td class="num">${b.window_5h_api_usd > 0 ? escapeHtml(formatUSD(b.window_5h_api_usd)) : '--'}</td>
            <td class="num">${b.weekly_api_usd > 0 ? escapeHtml(formatUSD(b.weekly_api_usd)) : '--'}</td>
            <td class="num">${b.est_monthly_api_usd > 0 ? escapeHtml(formatUSD(b.est_monthly_api_usd)) : '--'}</td>
            <td class="num">
              <div class="value-bar-wrap">
                <span>${mult > 0 ? escapeHtml(formatMultiplier(mult)) : '--'}</span>
                <div class="value-bar-track"><div class="value-bar-fill" style="width:${barPct}%"></div></div>
              </div>
            </td>
            <td class="text-muted">${escapeHtml(b.notes || '')}</td>
            <td>${actionHtml}</td>
          </tr>
        `;
      }).join('');
      benchBody.querySelectorAll('.btn-edit-benchmark').forEach(btn => {
        btn.addEventListener('click', () => {
          const drawer = document.getElementById('value-settings-drawer');
          const toggleBtn = document.getElementById('btn-toggle-value-settings');
          if (drawer) drawer.classList.remove('hidden');
          if (toggleBtn) toggleBtn.setAttribute('aria-expanded', 'true');
          const existing = rows.find(r => r.id === btn.dataset.id);
          if (!existing) return;
          if (document.getElementById('bench-id')) document.getElementById('bench-id').value = existing.id || '';
          if (document.getElementById('bench-provider')) document.getElementById('bench-provider').value = existing.provider || '';
          if (document.getElementById('bench-plan')) document.getElementById('bench-plan').value = existing.plan_name || '';
          if (document.getElementById('bench-cost')) document.getElementById('bench-cost').value = existing.monthly_cost_usd ?? 0;
          if (document.getElementById('bench-5h')) document.getElementById('bench-5h').value = existing.window_5h_api_usd ?? 0;
          const wkInput = document.getElementById('bench-weekly');
          if (wkInput) wkInput.value = existing.weekly_api_usd ?? 0;
          if (document.getElementById('bench-notes')) document.getElementById('bench-notes').value = existing.notes || '';
          if (wkInput && typeof wkInput.focus === 'function') wkInput.focus();
        });
      });
    }

    // Per-Account Cohort Table (Privacy-Mode aware!)
    const accBody = document.getElementById('value-accounts-body');
    if (accBody) {
      const accRows = Array.isArray(report.by_account) ? report.by_account : [];
      const findCal = (cals, cat, win) => (cals || []).find(c => c.category === cat && c.window === win);
      accBody.innerHTML = accRows.map(a => {
        const displayEmail = isPrivacyMode ? '[redacted]' : a.email;
        const c5h = findCal(a.calibrations, 'claude_gpt', '5h')?.implied_full_cap_usd;
        const cWk = findCal(a.calibrations, 'claude_gpt', 'weekly')?.implied_full_cap_usd;
        const g5h = findCal(a.calibrations, 'gemini', '5h')?.implied_full_cap_usd;
        const gWk = findCal(a.calibrations, 'gemini', 'weekly')?.implied_full_cap_usd;
        const realizedMultHtml = a.realized_multiplier != null
          ? ` <span class="text-muted text-xs">(${escapeHtml(formatMultiplier(a.realized_multiplier))})</span>`
          : '';
        return `
          <tr>
            <td><span class="${isPrivacyMode ? 'blurred-email' : ''}">${escapeHtml(displayEmail)}</span></td>
            <td>${escapeHtml(formatPlanBadge(a.plan_tier, a.monthly_cost_usd))}</td>
            <td class="num">${escapeHtml(formatUSD(a.realized_api_usd))}${realizedMultHtml}</td>
            <td class="num">${((a.cache_hit_rate || 0) * 100).toFixed(1)}%</td>
            <td class="num">${escapeHtml(formatUSD(c5h))} / ${escapeHtml(formatUSD(cWk))}</td>
            <td class="num">${escapeHtml(formatUSD(g5h))} / ${escapeHtml(formatUSD(gWk))}</td>
            <td class="num">${escapeHtml(formatMultiplier(a.value_multiplier))}</td>
          </tr>
        `;
      }).join('');
    }

    // Per-Model Breakdown Table
    const modelsBody = document.getElementById('value-models-body');
    if (modelsBody) {
      const mRows = Array.isArray(report.by_model) ? report.by_model : [];
      if (mRows.length === 0) {
        modelsBody.innerHTML = `<tr><td colspan="8" class="text-muted">No token metrics recorded in this period yet.</td></tr>`;
      } else {
        modelsBody.innerHTML = mRows.map(m => {
          const outTotal = (m.output_tokens || 0) + (m.thoughts_tokens || 0);
          const rateBtnHtml = m.model === 'unknown'
            ? '<span class="text-muted text-xs" title="Historical requests recorded before model capture">Legacy</span>'
            : `<button type="button" class="btn btn-sm btn-secondary btn-edit-model-price" data-pattern="${escapeHtml(m.pricing_pattern || m.model)}">${m.priced ? 'Edit' : 'Set Price'}</button>`;
          return `
            <tr>
              <td class="mono">${escapeHtml(m.model)}</td>
              <td class="num">${formatNumber(m.requests)}</td>
              <td class="num">${formatCompactNumber(m.uncached_input_tokens)}</td>
              <td class="num">${formatCompactNumber(m.cached_input_tokens)}</td>
              <td class="num">${formatCompactNumber(outTotal)}</td>
              <td class="num">${((m.cache_hit_rate || 0) * 100).toFixed(1)}%</td>
              <td class="num">${m.priced ? escapeHtml(formatUSD(m.api_value_usd)) : '<span class="text-warning">Unpriced</span>'}</td>
              <td>${rateBtnHtml}</td>
            </tr>
          `;
        }).join('');
        modelsBody.querySelectorAll('.btn-edit-model-price').forEach(btn => {
          btn.addEventListener('click', () => {
            const drawer = document.getElementById('value-settings-drawer');
            const toggleBtn = document.getElementById('btn-toggle-value-settings');
            if (drawer) drawer.classList.remove('hidden');
            if (toggleBtn) toggleBtn.setAttribute('aria-expanded', 'true');
            const pat = btn.dataset.pattern || '';
            const existing = (report.pricing_catalog || []).find(p => p.model_pattern === pat);
            const patEl = document.getElementById('price-pattern');
            if (patEl) patEl.value = pat;
            if (existing) {
              if (document.getElementById('price-display')) document.getElementById('price-display').value = existing.display_name || '';
              if (document.getElementById('price-input')) document.getElementById('price-input').value = existing.input_per_million;
              if (document.getElementById('price-cached')) document.getElementById('price-cached').value = existing.cached_input_per_million;
              if (document.getElementById('price-write')) document.getElementById('price-write').value = existing.cache_write_per_million;
              if (document.getElementById('price-output')) document.getElementById('price-output').value = existing.output_per_million;
            }
          });
        });
      }
    }

    // Custom override chips inside editor drawer
    const priceChips = document.getElementById('pricing-overrides-list');
    if (priceChips) {
      const overrides = (report.pricing_catalog || []).filter(p => p.is_override);
      priceChips.innerHTML = overrides.map(p => `
        <span class="value-override-chip">
          <span>${escapeHtml(p.model_pattern)}: $${p.input_per_million}/$${p.output_per_million}</span>
          <button type="button" data-pattern="${escapeHtml(p.model_pattern)}" title="Reset override">✕</button>
        </span>
      `).join('');
      priceChips.querySelectorAll('button').forEach(btn => {
        btn.addEventListener('click', async () => {
          await fetch(`/api/analytics/pricing?model_pattern=${encodeURIComponent(btn.dataset.pattern)}`, { method: 'DELETE' });
          await fetchPlanValue();
        });
      });
    }

    const benchChips = document.getElementById('benchmarks-custom-list');
    if (benchChips) {
      const customBench = (report.benchmarks || []).filter(b => b.is_custom && !b.is_measured);
      benchChips.innerHTML = customBench.map(b => `
        <span class="value-override-chip">
          <span>${escapeHtml(b.plan_name)} ($${b.weekly_api_usd}/wk)</span>
          <button type="button" data-id="${escapeHtml(b.id)}" title="Reset to default">✕</button>
        </span>
      `).join('');
      benchChips.querySelectorAll('button').forEach(btn => {
        btn.addEventListener('click', async () => {
          await fetch(`/api/analytics/benchmarks?id=${encodeURIComponent(btn.dataset.id)}`, { method: 'DELETE' });
          await fetchPlanValue();
        });
      });
    }
  }

  if (typeof globalThis !== 'undefined' && globalThis.__antigravityTestHooks) {
    Object.assign(globalThis.__antigravityTestHooks, {
      parseModelTierInfo,
      getVisibleAccountModelRules,
      getModelRuleCategory,
      computeExclusiveModelMap,
      createAccountCard,
      formatRefreshDuration,
      formatUSD,
      formatMultiplier,
      formatPlanBadge,
      formatConfidenceBadge,
      renderPlanValueReport,
      isSafeHttpsUrl,
      extractVerificationInfo,
      handleVerificationStateFromEvent,
      getPendingVerifications: () => Array.from(pendingVerifications.values()),
      clearPendingVerifications: () => {
        pendingVerifications.clear();
        dismissedVerificationTimestamps.clear();
      },
      setPrivacyMode: (v) => { isPrivacyMode = Boolean(v); },
      setAccountsData: (accounts) => { rawAccountsData = accounts; },
      setAppConfig: (cfg) => { currentAppConfig = cfg; }
    });
  }
})();
