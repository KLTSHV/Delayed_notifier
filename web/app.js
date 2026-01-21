const API = "http://localhost:8081";

const el = (id) => document.getElementById(id);

function nowPlusSeconds(sec) {
  const d = new Date(Date.now() + sec * 1000);
  return d.toISOString();
}

async function apiJson(path, options = {}) {
  const res = await fetch(`${API}${path}`, {
    ...options,
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
  });
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (_) {}
  if (!res.ok) {
    const msg = (data && data.error) ? data.error : text || res.statusText;
    throw new Error(msg);
  }
  return data;
}

async function loadList() {
  const list = el("list");
  list.innerHTML = `<div class="small">Загрузка…</div>`;

  const items = await apiJson(`/notify?limit=50`, { method: "GET" });

  if (!items.length) {
    list.innerHTML = `<div class="small">Пока нет уведомлений.</div>`;
    return;
  }

  list.innerHTML = "";
  for (const n of items) {
    const div = document.createElement("div");
    div.className = "item";
    div.innerHTML = `
      <div class="top">
        <div>
          <div><strong>#${n.id}</strong> <span class="badge">${n.status}</span></div>
          <div class="small">To: ${escapeHtml(n.recipient_email)}</div>
        </div>
        <div class="small">send_at: ${new Date(n.send_at).toLocaleString()}</div>
      </div>
      <div class="small">attempt: ${n.attempt} · next_attempt_at: ${new Date(n.next_attempt_at).toLocaleString()}</div>
      <div style="margin-top:10px; white-space:pre-wrap">${escapeHtml(n.message)}</div>
      <div class="actions">
        <button class="secondary" data-action="refresh" data-id="${n.id}">Обновить статус</button>
        <button class="secondary" data-action="cancel" data-id="${n.id}">Отменить</button>
      </div>
    `;
    div.addEventListener("click", async (e) => {
      const btn = e.target.closest("button");
      if (!btn) return;
      const id = btn.getAttribute("data-id");
      const action = btn.getAttribute("data-action");
      try {
        if (action === "refresh") {
          await apiJson(`/notify/${id}`, { method: "GET" });
          await loadList();
        }
        if (action === "cancel") {
          await fetch(`${API}/notify/${id}`, { method: "DELETE" }).then(async (r) => {
            if (!r.ok) throw new Error(await r.text());
          });
          await loadList();
        }
      } catch (err) {
        alert(err.message || String(err));
      }
    });

    list.appendChild(div);
  }
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#039;"
  }[c]));
}

document.addEventListener("DOMContentLoaded", () => {
  el("btnNowPlus30").addEventListener("click", () => {
    el("sendAt").value = nowPlusSeconds(30);
  });

  el("refresh").addEventListener("click", () => loadList());

  el("createForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const payload = {
      recipient_email: el("recipient").value.trim(),
      message: el("message").value.trim(),
      send_at: el("sendAt").value.trim(),
    };

    try {
      const res = await apiJson(`/notify`, { method: "POST", body: JSON.stringify(payload) });
      el("createResult").textContent = `Создано уведомление #${res.id}`;
      await loadList();
    } catch (err) {
      el("createResult").textContent = `Ошибка: ${err.message || String(err)}`;
    }
  });

  loadList().catch((e) => console.error(e));
});