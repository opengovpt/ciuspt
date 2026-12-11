'use strict';
// ciusptd local browser page: offline CIUS-PT XML inspection and human-in-the-loop FE-AP approvals.
// Every string inserted into the DOM goes in as plain text, never as markup.

const $ = (id) => document.getElementById(id);
const el = (tag, text, cls) => {
  const e = document.createElement(tag);
  if (text != null) e.textContent = text;
  if (cls) e.className = cls;
  return e;
};

const MAX_XML_BYTES = 16 * 1024 * 1024;
let approverToken = '';
let lastState = null;
let lastFile = null;
let ended = false;
let payloadReqSeq = 0;

function quoted(path) {
  if (/^[\w/.:-]+$/.test(path) || /^([A-Za-z]:\\|\\\\)[\w\\/.:-]+$/.test(path)) return path;
  if (/^[A-Za-z]:\\/.test(path) || path.startsWith('\\\\')) return '"' + path + '"';
  return "'" + path.replace(/'/g, "'\\''") + "'";
}

function bytesToBase64(bytes) {
  let binary = '';
  const chunk = 8192;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(binary);
}

async function appPost(path, payload) {
  return fetch(path, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Ciusptd-App': '1',
    },
    cache: 'no-store',
    body: JSON.stringify(payload),
  });
}

async function approverFetch(method, path) {
  return fetch(path, {
    method,
    headers: {
      'Authorization': 'Bearer ' + approverToken,
    },
    cache: 'no-store',
  });
}

function renderEnvironment(st) {
  const pill = $('env-pill');
  const banner = $('env-banner');
  // Always check prod FIRST so production is never masked as test/localTest.
  if (st.env === 'prod') {
    pill.textContent = 'PRODUÇÃO FE-AP';
    pill.className = 'badge bad';
    banner.textContent = 'ATENÇÃO — AMBIENTE DE PRODUÇÃO FE-AP (' + st.target + '). As confirmações enviam faturas reais para entidades públicas.';
    banner.className = 'notice bad';
  } else if (st.localTest) {
    pill.textContent = 'Simulador local';
    pill.className = 'badge ok';
    banner.textContent = 'Ligado a simulador local FE-AP (' + st.target + '). Nada sai deste computador.';
    banner.className = 'notice ok';
  } else {
    pill.textContent = 'Pré-Produção FE-AP';
    pill.className = 'badge warn';
    banner.textContent = 'Ambiente de Pré-Produção FE-AP (' + st.target + '). Use para testes de integração e certificação.';
    banner.className = 'notice warn';
  }
}

function addMetric(dl, label, value) {
  const wrap = el('div', null, 'metric');
  wrap.append(el('dt', label), el('dd', String(value)));
  dl.append(wrap);
}

function renderInspect(name, data) {
  $('inspect-filename').textContent = name;
  const badge = $('inspect-badge');
  const errCount = data.problems ? data.problems.length : 0;
  if (data.valid) {
    badge.textContent = 'Válido CIUS-PT 2.1.1';
    badge.className = 'badge ok';
  } else {
    badge.textContent = errCount === 1 ? '1 problema encontrado' : errCount + ' problemas encontrados';
    badge.className = 'badge bad';
  }
  const s = data.summary || {};
  const dl = $('inspect-metrics');
  dl.replaceChildren();
  addMetric(dl, 'Documento', (s.typeCode || '') + ' · ' + (s.id || '—'));
  addMetric(dl, 'Data / Vencimento', (s.issueDate || '—') + (s.dueDate ? ' · ' + s.dueDate : ''));
  addMetric(dl, 'Fornecedor', (s.supplierName || '—') + ' (' + (s.supplierVat || '—') + ')');
  addMetric(dl, 'Entidade pública', (s.customerName || '—') + ' (' + (s.customerVat || '—') + ')');
  addMetric(dl, 'Compromisso / Cabimento', (s.compromisso || '—') + ' / ' + (s.cabimento || '—'));
  addMetric(dl, 'Linhas / Anexos', (s.lineCount || 0) + ' / ' + (s.attachmentCount || 0));
  addMetric(dl, 'Base tributável', (s.taxExclusiveAmount || '0.00') + ' ' + (s.currency || 'EUR'));
  addMetric(dl, 'IVA / Impostos', (s.taxAmount || '0.00') + ' ' + (s.currency || 'EUR'));
  addMetric(dl, 'Total a pagar', (s.payableAmount || '0.00') + ' ' + (s.currency || 'EUR'));

  const taxCard = $('tax-card');
  const taxBody = $('tax-body');
  taxBody.replaceChildren();
  if (s.taxBreakdown && s.taxBreakdown.length > 0) {
    for (const row of s.taxBreakdown) {
      const tr = el('tr');
      tr.append(
        el('td', row.category, 'mono'),
        el('td', row.taxScheme, 'mono'),
        el('td', row.percent + '%', 'mono'),
        el('td', row.taxableAmount, 'mono'),
        el('td', row.taxAmount, 'mono'),
        el('td', row.exemptionReasonCode || '—', 'mono'),
      );
      taxBody.append(tr);
    }
    taxCard.hidden = false;
  } else {
    taxCard.hidden = true;
  }

  const pCard = $('problems-card');
  const pBody = $('problems-body');
  pBody.replaceChildren();
  if (data.problems && data.problems.length > 0) {
    $('problems-title').textContent = data.problems.length === 1 ? '1 problema de validação' : data.problems.length + ' problemas de validação';
    for (const p of data.problems) {
      const tr = el('tr');
      tr.append(el('td', p.rule || '—', 'mono'), el('td', p.field || '—', 'mono'), el('td', p.message));
      pBody.append(tr);
    }
    pCard.hidden = false;
  } else {
    pCard.hidden = true;
  }
  $('inspect-result').hidden = false;
}

async function runInspect() {
  if (!lastFile) return;
  const st = $('inspect-status');
  st.textContent = 'A validar ' + lastFile.name + '…';
  st.className = 'notice';
  st.hidden = false;
  try {
    const r = await appPost('/app/ciuspt/inspect', {
      xmlBase64: lastFile.xmlBase64,
      strict: $('strict-feap').checked,
    });
    const j = await r.json().catch(() => ({}));
    if (!r.ok) {
      $('inspect-result').hidden = true;
      st.textContent = j.detail || 'Erro ao validar XML (' + r.status + ')';
      st.className = 'notice bad';
      return;
    }
    st.hidden = true;
    renderInspect(lastFile.name, j);
  } catch (e) {
    st.textContent = 'O ciusptd não respondeu.';
    st.className = 'notice bad';
  }
}

function renderSubmissions(subs) {
  const list = $('subs-list');
  list.replaceChildren();
  $('subs-empty').hidden = subs.length > 0;
  for (const sub of subs) {
    const card = el('div', null, 'sub-card');
    const head = el('div', null, 'result-head');
    const title = sub.operation + (sub.dryRun ? ' [SIMULAÇÃO dryRun]' : '');
    head.append(el('h3', title));
    const badge = el('span', sub.status, 'badge ' + (sub.status === 'sent' ? 'ok' : sub.status === 'failed' ? 'bad' : 'warn'));
    head.append(badge);
    card.append(head);

    const dl = el('dl', null, 'metrics');
    addMetric(dl, 'Ambiente', sub.environment);
    const shaWrap = el('div', null, 'metric');
    shaWrap.append(el('dt', 'SHA-256 (integral)'), el('dd', sub.sha256, 'sha-full'));
    dl.append(shaWrap);
    if (sub.summary) {
      addMetric(dl, 'Documento', sub.summary.id);
      addMetric(dl, 'Entidade pública', sub.summary.customerName + ' (' + sub.summary.customerVat + ')');
      addMetric(dl, 'Total a pagar', sub.summary.payableAmount + ' ' + sub.summary.currency);
      if (sub.summary.compromisso) addMetric(dl, 'Compromisso', sub.summary.compromisso);
    }
    if (sub.sendResult) {
      addMetric(dl, 'FE-AP RequestId', sub.sendResult.requestId);
    }
    if (sub.error) {
      addMetric(dl, 'Erro', sub.error);
    }
    card.append(dl);

    const actions = el('div', null, 'row');
    actions.style.marginTop = '.75rem';
    if (sub.status === 'pending') {
      const inspectBtn = el('button', 'Ver XML/Payload', 'quiet');
      inspectBtn.type = 'button';
      inspectBtn.addEventListener('click', async () => {
        const reqSeq = ++payloadReqSeq;
        const dlg = $('payload-dialog');
        $('payload-title').textContent = sub.operation + ' · ' + sub.id;
        $('payload-sha').textContent = 'SHA-256: ' + sub.sha256;
        $('payload-body').textContent = 'A carregar payload…';
        if (!dlg.open) dlg.showModal();
        try {
          const r = await approverFetch('GET', sub.payloadUrl);
          const text = r.ok ? await r.text() : 'Erro ao carregar payload (' + r.status + ')';
          if (reqSeq !== payloadReqSeq) return;
          $('payload-body').textContent = text;
        } catch (e) {
          if (reqSeq !== payloadReqSeq) return;
          $('payload-body').textContent = 'O ciusptd não respondeu.';
        }
      });

      const confirmBtn = el('button', sub.environment === 'prod' ? 'Confirmar envio em PRODUÇÃO' : 'Confirmar envio para FE-AP', sub.environment === 'prod' ? 'danger' : '');
      confirmBtn.type = 'button';
      confirmBtn.addEventListener('click', async () => {
        const docDesc = sub.summary
          ? (sub.summary.id || 'sem ID') + ' · ' + (sub.summary.customerName || '—') + ' (' + (sub.summary.customerVat || '—') + ') · ' + (sub.summary.payableAmount || '0.00') + ' ' + (sub.summary.currency || 'EUR')
          : sub.operation + ' · ' + sub.id.slice(0, 12);
        const dryNote = sub.dryRun ? ' [SIMULAÇÃO dryRun]' : '';
        const msg = sub.environment === 'prod'
          ? 'CONFIRMAÇÃO DE PRODUÇÃO: enviar ' + docDesc + dryNote + ' para a FE-AP em PRODUÇÃO? (SHA-256 ' + sub.sha256.slice(0, 16) + '…)'
          : 'Confirmar envio de ' + docDesc + dryNote + ' para ' + sub.environment + '? (SHA-256 ' + sub.sha256.slice(0, 16) + '…)';
        if (!confirm(msg)) return;
        confirmBtn.disabled = true;
        await approverFetch('POST', sub.confirmUrl + '?sha256=' + encodeURIComponent(sub.sha256));
        await pollSession();
      });

      const cancelBtn = el('button', 'Cancelar', 'quiet');
      cancelBtn.type = 'button';
      cancelBtn.addEventListener('click', async () => {
        await approverFetch('DELETE', '/v1/submissions/' + sub.id);
        await pollSession();
      });

      actions.append(inspectBtn, confirmBtn, cancelBtn);
      card.append(actions);
    } else if (sub.status !== 'sending') {
      const delBtn = el('button', 'Remover', 'quiet');
      delBtn.type = 'button';
      delBtn.addEventListener('click', async () => {
        await approverFetch('DELETE', '/v1/submissions/' + sub.id);
        await pollSession();
      });
      actions.append(delBtn);
      card.append(actions);
    }
    list.append(card);
  }
}

async function pollSession() {
  if (ended) return;
  try {
    const r = await fetch('/app/state', {cache: 'no-store'});
    if (!r.ok) throw new Error(String(r.status));
    const st = await r.json();
    lastState = st;
    $('offline').hidden = true;
    $('version').textContent = 'ciusptd ' + st.ciusptd;
    $('desktop').textContent = JSON.stringify({mcpServers: {ciuspt: {command: st.program, args: ['mcp']}}}, null, 2);
    $('code').textContent = 'claude mcp add ciuspt -- ' + quoted(st.program) + ' mcp';
    $('codex').textContent = 'codex mcp add ciuspt -- ' + quoted(st.program) + ' mcp';
    renderEnvironment(st);

    if (st.connected && approverToken) {
      const ar = await approverFetch('GET', '/v1/app');
      if (ar.ok) {
        const data = await ar.json();
        $('connect-box').hidden = true;
        $('session-box').hidden = false;
        $('session-user').textContent = 'Ligado como ' + data.user;
        $('session-target').textContent = 'Destino: ' + data.env + ' (' + data.target + ')';
        renderSubmissions(data.submissions || []);
        return;
      }
      approverToken = '';
    }
    $('session-box').hidden = true;
    $('connect-box').hidden = false;
    $('connect-btn').textContent = st.connected ? 'Desbloquear sessão ativa' : 'Ligar à FE-AP';
  } catch (e) {
    $('offline').hidden = false;
  }
}

$('connect-form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  $('connect-err').hidden = true;
  const payload = {
    user: $('feap-user').value.trim(),
    password: $('feap-pass').value,
  };
  if ($('basic-user').value.trim()) payload.basicUser = $('basic-user').value.trim();
  if ($('basic-pass').value) payload.basicPass = $('basic-pass').value;
  try {
    const r = await appPost('/app/connect', payload);
    const j = await r.json().catch(() => ({}));
    if (!r.ok) {
      $('connect-err').textContent = j.detail || 'Não foi possível ligar (' + r.status + ')';
      $('connect-err').hidden = false;
      return;
    }
    approverToken = j.token;
    $('feap-pass').value = '';
    $('basic-pass').value = '';
    await pollSession();
  } catch (e) {
    $('connect-err').textContent = 'O ciusptd não respondeu.';
    $('connect-err').hidden = false;
  }
});

$('clear-history').addEventListener('click', async () => {
  await approverFetch('DELETE', '/v1/submissions?completed=true');
  await pollSession();
});

$('disconnect').addEventListener('click', async () => {
  if (!confirm('Desligar a conta FE-AP e limpar todas as pré-visualizações em memória?')) return;
  const r = await approverFetch('POST', '/v1/app/disconnect');
  if (r.ok) {
    approverToken = '';
    await pollSession();
  }
});

$('quit').addEventListener('click', async () => {
  if (!confirm('Terminar o ciusptd? Todas as credenciais e pré-visualizações em memória serão apagadas.')) return;
  try {
    const r = approverToken ? await approverFetch('POST', '/v1/app/quit') : await appPost('/app/quit-offline', {});
    if (r.ok) {
      ended = true;
      approverToken = '';
      $('work').hidden = true;
      $('quit').hidden = true;
      $('ended').hidden = false;
    }
  } catch (e) {
    $('offline').hidden = false;
  }
});

const dropzone = $('dropzone');
const fileInput = $('file');
$('pick').addEventListener('click', (ev) => { ev.stopPropagation(); fileInput.click(); });
dropzone.addEventListener('click', () => fileInput.click());
dropzone.addEventListener('dragover', (ev) => { ev.preventDefault(); dropzone.classList.add('drag'); });
dropzone.addEventListener('dragleave', () => dropzone.classList.remove('drag'));
dropzone.addEventListener('drop', (ev) => {
  ev.preventDefault();
  dropzone.classList.remove('drag');
  if (ev.dataTransfer && ev.dataTransfer.files && ev.dataTransfer.files[0]) handleFile(ev.dataTransfer.files[0]);
});
fileInput.addEventListener('change', () => {
  if (fileInput.files && fileInput.files[0]) {
    handleFile(fileInput.files[0]);
    fileInput.value = '';
  }
});
$('strict-feap').addEventListener('change', () => { if (lastFile) runInspect(); });

async function handleFile(file) {
  if (file.size > MAX_XML_BYTES) {
    $('inspect-status').textContent = 'O ficheiro excede o limite de 16 MiB.';
    $('inspect-status').className = 'notice bad';
    $('inspect-status').hidden = false;
    return;
  }
  const buf = await file.arrayBuffer();
  lastFile = {name: file.name, xmlBase64: bytesToBase64(new Uint8Array(buf))};
  await runInspect();
}

for (const b of document.querySelectorAll('[data-copy]')) {
  b.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText($(b.dataset.copy).textContent);
      b.textContent = 'Copiado';
      setTimeout(() => { b.textContent = 'Copiar'; }, 2000);
    } catch (e) {}
  });
}

$('payload-close').addEventListener('click', () => {
  const dlg = $('payload-dialog');
  if (dlg.open) dlg.close();
});

pollSession();
setInterval(pollSession, 2500);
