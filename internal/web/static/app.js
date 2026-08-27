const API = '/api/v1';

function qs(sel) { return document.querySelector(sel); }

function parseTags(str) {
  const tags = {};
  if (!str) return tags;
  str.split(',').forEach(pair => {
    const [k, v] = pair.split('=');
    if (k && v !== undefined) tags[k.trim()] = v.trim();
  });
  return tags;
}

async function api(path, opts) {
  const res = await fetch(path, opts);
  return res.json();
}

async function checkHealth() {
  try {
    const r = await fetch('/healthz');
    const el = qs('#health');
    if (r.ok) {
      el.textContent = '运行中';
      el.className = 'health ok';
    } else {
      el.textContent = '异常';
      el.className = 'health bad';
    }
  } catch (e) {
    qs('#health').textContent = '不可达';
    qs('#health').className = 'health bad';
  }
}

async function loadEvents() {
  const source = qs('#filter-source').value;
  const level = qs('#filter-level').value;
  const q = new URLSearchParams();
  if (source) q.set('source', source);
  if (level) q.set('level', level);
  const data = await api(`${API}/events?${q}`);
  const tbody = qs('#events-table tbody');
  tbody.innerHTML = '';
  (data.items || []).forEach(ev => {
    const tr = document.createElement('tr');
    tr.innerHTML = `<td>${ev.id}</td><td>${ev.source}</td><td>${ev.level}</td><td>${ev.title}</td><td>${ev.status}</td><td>${ev.dedup_count}</td><td>${new Date(ev.occurred_at * 1000).toLocaleString()}</td>`;
    tr.onclick = () => showEventDetail(ev.id);
    tbody.appendChild(tr);
  });
}

async function showEventDetail(id) {
  const data = await api(`${API}/events/${id}`);
  const el = qs('#event-detail');
  el.classList.remove('hidden');
  const ev = data.event || {};
  const dels = (data.deliveries || []).map(d => `<li>${d.channel} → ${d.target} (${d.status})</li>`).join('');
  const audits = (data.audit_logs || []).map(a => `<li>${a.action} by ${a.operator}</li>`).join('');
  el.innerHTML = `<h3>事件 #${ev.id} 详情</h3>
    <p><strong>${ev.title}</strong> [${ev.level}]</p>
    <p>${ev.message || ''}</p>
    <button class="ack-btn" data-id="${ev.id}">确认告警</button>
    <h4>投递</h4><ul>${dels || '<li>无</li>'}</ul>
    <h4>审计</h4><ul>${audits || '<li>无</li>'}</ul>`;
  el.querySelector('.ack-btn').onclick = () => acknowledgeEvent(ev.id);
}

async function loadRoutes() {
  const data = await api(`${API}/routes`);
  const tbody = qs('#routes-table tbody');
  tbody.innerHTML = '';
  (data.items || []).forEach(r => {
    const tr = document.createElement('tr');
    tr.innerHTML = `<td>${r.id}</td><td>${r.name}</td><td>${r.source_match}</td><td>${(r.level_match || []).join(',')}</td><td>${r.priority}</td><td>${r.enabled ? '是' : '否'}</td><td><button class="del-route-btn" data-id="${r.id}">删除</button></td>`;
    tbody.appendChild(tr);
  });
  document.querySelectorAll('.del-route-btn').forEach(btn => {
    btn.onclick = async () => {
      const id = btn.dataset.id;
      const res = await fetch(`${API}/routes/${id}`, { method: 'DELETE' });
      const rdata = await res.json();
      alert('删除状态: ' + res.status + ' ' + JSON.stringify(rdata));
      loadRoutes();
    };
  });
}

async function loadDeliveries() {
  const channel = qs('#delivery-channel').value;
  const status = qs('#delivery-status').value;
  const q = new URLSearchParams();
  if (channel) q.set('channel', channel);
  if (status) q.set('status', status);
  const data = await api(`${API}/deliveries?${q}`);
  const tbody = qs('#deliveries-table tbody');
  tbody.innerHTML = '';
  (data.items || []).forEach(d => {
    const tr = document.createElement('tr');
    const canRetry = d.status === 'FAILED' || d.status === 'RETRYING';
    tr.innerHTML = `<td>${d.id}</td><td>${d.event_id}</td><td>${d.channel}</td><td>${d.target}</td><td>${d.status}</td><td>${d.last_error || ''}</td><td>${canRetry ? `<button class="retry-btn" data-id="${d.id}">重试</button>` : ''}</td>`;
    tbody.appendChild(tr);
  });
  document.querySelectorAll('.retry-btn').forEach(btn => {
    btn.onclick = async () => {
      const id = btn.dataset.id;
      const res = await fetch(`${API}/deliveries/${id}/retry`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ operator: 'web', reason: 'manual retry from dashboard' }),
      });
      const rdata = await res.json();
      alert('重试状态: ' + res.status + ' ' + JSON.stringify(rdata));
      loadDeliveries();
    };
  });
}

async function loadAudits() {
  const entityType = qs('#audit-entity-type').value;
  const entityId = qs('#audit-entity-id').value;
  const q = new URLSearchParams();
  if (entityType) q.set('entity_type', entityType);
  if (entityId) q.set('entity_id', entityId);
  const data = await api(`${API}/audits?${q}`);
  const tbody = qs('#audits-table tbody');
  tbody.innerHTML = '';
  (data.items || []).forEach(a => {
    const tr = document.createElement('tr');
    tr.innerHTML = `<td>${a.id}</td><td>${a.entity_type}#${a.entity_id}</td><td>${a.action}</td><td>${a.operator}</td><td>${a.reason || ''}</td><td>${a.created_at}</td>`;
    tbody.appendChild(tr);
  });
}

async function loadStats() {
  const data = await api(`${API}/stats`);
  qs('#stats-result').textContent = JSON.stringify(data, null, 2);
}

async function acknowledgeEvent(id) {
  const res = await fetch(`${API}/events/${id}/ack`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ operator: 'web', reason: 'acknowledged from dashboard' }),
  });
  const data = await res.json();
  alert('确认状态: ' + res.status + ' ' + JSON.stringify(data));
  showEventDetail(id);
}

async function submitEvent(e) {
  e.preventDefault();
  const payload = {
    source: qs('#ev-source').value,
    level: qs('#ev-level').value,
    title: qs('#ev-title').value,
    message: qs('#ev-message').value,
    occurred_at: Math.floor(Date.now() / 1000),
    tags: parseTags(qs('#ev-tags').value),
  };
  const res = await fetch(`${API}/events`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  const data = await res.json();
  qs('#report-result').textContent = JSON.stringify({ status: res.status, body: data }, null, 2);
}

async function submitRoute(e) {
  e.preventDefault();
  const levels = qs('#route-levels').value.split(',').map(s => s.trim()).filter(Boolean);
  const tags = parseTags(qs('#route-tags').value);
  const channel = qs('#route-channel').value;
  const target = qs('#route-target').value;
  const configMap = {};
  if (channel === 'webhook') configMap.url = target;
  else if (channel === 'sms') configMap.phone = target;
  else configMap.to = target;
  const payload = {
    name: qs('#route-name').value,
    source_match: qs('#route-source').value,
    level_match: levels,
    tag_match: tags,
    channels: [{ type: channel, config: configMap }],
    priority: parseInt(qs('#route-priority').value || '0', 10),
    enabled: true,
  };
  const res = await fetch(`${API}/routes`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  alert('路由创建状态: ' + res.status);
  if (res.ok) loadRoutes();
}

document.querySelectorAll('.tab').forEach(btn => {
  btn.onclick = () => {
    document.querySelectorAll('.tab').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
    btn.classList.add('active');
    qs('#' + btn.dataset.tab).classList.add('active');
  };
});

qs('#refresh-events').onclick = loadEvents;
qs('#refresh-deliveries').onclick = loadDeliveries;
qs('#refresh-audits').onclick = loadAudits;
qs('#refresh-stats').onclick = loadStats;
qs('#event-form').onsubmit = submitEvent;
qs('#route-form').onsubmit = submitRoute;

checkHealth();
loadEvents();
loadRoutes();
loadDeliveries();
loadAudits();
loadStats();
