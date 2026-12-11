(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const state = { cfg: null, upcoming: [], files: [], recent: [] };
  const logKeys = new Set();
  const MAX_LOG = 400;
  let logEl;

  const statusText = {
    pending: "待执行",
    running: "下载中",
    done: "完成",
    failed: "失败",
    skipped: "跳过",
  };

  function fmtBytes(n) {
    if (n == null) return "–";
    n = Number(n);
    if (n >= 1e12) return (n / 1e12).toFixed(2) + " TB";
    if (n >= 1e9) return (n / 1e9).toFixed(2) + " GB";
    if (n >= 1e6) return (n / 1e6).toFixed(1) + " MB";
    if (n >= 1e3) return (n / 1e3).toFixed(1) + " KB";
    return n + " B";
  }

  let trafficChart = null;
  let trafficRange = "24h";

  function trafficLabel(ts, bucket) {
    const d = new Date(ts * 1000);
    const md = pad(d.getMonth() + 1) + "-" + pad(d.getDate());
    if (bucket === "day") return md;
    return d.getHours() === 0 ? md : pad(d.getHours()) + ":00";
  }

  function initTraffic() {
    const canvas = $("trafficChart");
    if (!canvas || typeof Chart === "undefined") return;
    trafficChart = new Chart(canvas, {
      type: "bar",
      data: {
        labels: [],
        datasets: [{
          label: "下行流量",
          data: [],
          backgroundColor: "rgba(47, 129, 247, .55)",
          hoverBackgroundColor: "#4a9bff",
          borderRadius: 4,
          maxBarThickness: 22,
        }],
      },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: { duration: 300, easing: "easeOutQuart" },
        plugins: {
          legend: { display: false },
          tooltip: {
            callbacks: {
              label: (ctx) => " " + fmtBytes(ctx.raw),
            },
          },
        },
        scales: {
          x: {
            ticks: { color: "#6b7280", maxRotation: 0, autoSkip: true, maxTicksLimit: 12 },
            grid: { display: false },
          },
          y: {
            beginAtZero: true,
            ticks: { color: "#6b7280", callback: (v) => fmtBytes(v) },
            grid: { color: "rgba(255, 255, 255, .05)" },
          },
        },
      },
    });
    document.querySelectorAll("#trafficTabs .range-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        if (btn.dataset.range === trafficRange) return;
        trafficRange = btn.dataset.range;
        document.querySelectorAll("#trafficTabs .range-btn").forEach((b) => {
          b.classList.toggle("active", b === btn);
        });
        loadTraffic();
      });
    });
    loadTraffic();
    setInterval(loadTraffic, 60000);
  }

  async function loadTraffic() {
    if (!trafficChart) return;
    try {
      const r = await fetch("/api/traffic?range=" + trafficRange, { cache: "no-store" });
      if (!r.ok) return;
      const d = await r.json();
      trafficChart.data.labels = d.points.map((p) => trafficLabel(p.ts, d.bucket));
      trafficChart.data.datasets[0].data = d.points.map((p) => p.bytes);
      trafficChart.update();
      $("trafficTotal").textContent =
        "合计 " + fmtBytes(d.total) + (d.bucket === "day" ? " · 按天" : " · 按小时");
    } catch (_) {}
  }

  const pad = (x) => String(x).padStart(2, "0");

  function hms(ts) {
    const d = new Date(ts * 1000);
    return pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":" + pad(d.getSeconds());
  }

  function hm(ts) {
    const d = new Date(ts * 1000);
    return pad(d.getHours()) + ":" + pad(d.getMinutes());
  }

  function dayLabel(ts) {
    const d = new Date(ts * 1000);
    const now = new Date();
    const sameDay = d.toDateString() === now.toDateString();
    if (sameDay) return "今天";
    const t = new Date(now.getTime() + 86400000);
    if (d.toDateString() === t.toDateString()) return "明天";
    return pad(d.getMonth() + 1) + "-" + pad(d.getDate());
  }

  function ago(ts) {
    if (!ts) return "从未";
    const sec = Math.max(0, Date.now() / 1000 - ts);
    if (sec < 60) return Math.floor(sec) + " 秒前";
    if (sec < 3600) return Math.floor(sec / 60) + " 分钟前";
    if (sec < 86400) return Math.floor(sec / 3600) + " 小时前";
    return Math.floor(sec / 86400) + " 天前";
  }

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }

  function toast(msg, isErr) {
    const t = $("toast");
    t.textContent = msg;
    t.className = "toast show" + (isErr ? " err" : "");
    clearTimeout(toast._t);
    toast._t = setTimeout(() => (t.className = "toast"), 2600);
  }

  function setBar(id, ratio) {
    const r = Math.max(0, Math.min(1, ratio || 0));
    $(id).style.width = (r * 100).toFixed(1) + "%";
  }

  function renderStatus(s) {
    state.cfg = s.config;
    state.upcoming = s.upcoming || [];
    state.files = s.files || [];
    state.recent = s.recent || [];
    $("ver").textContent = "v" + s.version;

    const c = s.config;
    const today = s.today || { bytes: 0, files: 0, attempts: 0, failures: 0 };
    $("kBytes").textContent = fmtBytes(today.bytes);
    const cap = c.max_daily_gb * 1e9;
    setBar("kBytesBar", cap > 0 ? today.bytes / cap : 0);
    $("kBytesSub").textContent = "上限 " + c.max_daily_gb + " GB · " +
      (cap > 0 ? Math.min(100, (today.bytes / cap) * 100).toFixed(0) : 0) + "%";

    $("kFiles").textContent = today.files + " / " + c.daily_files;
    setBar("kFilesBar", c.daily_files > 0 ? today.files / c.daily_files : 0);
    $("kFilesSub").textContent = "目标 " + c.daily_files + " 个文件 / 天";

    $("kTries").textContent = today.attempts;
    $("kFailSub").textContent = "失败 " + today.failures + " 次";

    $("kActive").textContent = s.active;
    $("kActiveSub").textContent = "并发上限 " + c.max_concurrent;

    if (state.upcoming.length > 0) {
      const nxt = state.upcoming[0];
      $("kNext").textContent = hm(nxt.ts);
      $("kNextSub").textContent = dayLabel(nxt.ts) + (nxt.manual ? " · 手动" : " · 计划");
    } else {
      $("kNext").textContent = "–";
      $("kNextSub").textContent = "暂无待执行槽位";
    }

    $("cWindow").textContent = pad(c.active_hours[0]) + ":00 – " + pad(c.active_hours[1]) + ":00";
    $("cGap").textContent = c.min_gap_minutes + " 分钟";
    $("cCooldown").textContent = c.file_cooldown_hours + " 小时";
    $("cFileGB").textContent = c.max_file_gb + " GB";
    $("cSpeed").textContent = c.speed_limit_mbps > 0 ? c.speed_limit_mbps + " Mbps" : "不限速";
    $("cState").textContent = c.state_path;
    $("logCap").textContent = c.storage_max_disk_mb + " MB / " + c.storage_max_age_days + " 天";

    renderUpcoming();
    renderFiles();
    renderRecent();

    const btn = $("triggerBtn");
    btn.disabled = !c.allow_manual_trigger;
    btn.title = c.allow_manual_trigger ? "插入一个立即执行的下载槽位" : "配置未启用手动触发";
  }

  function renderUpcoming() {
    const ul = $("upcoming");
    ul.textContent = "";
    if (!state.upcoming.length) {
      ul.appendChild(el("li", "empty", "暂无待执行槽位"));
      return;
    }
    state.upcoming.forEach((sl) => {
      const li = el("li");
      const left = el("div");
      left.appendChild(el("span", "t", hm(sl.ts)));
      left.appendChild(el("span", "d", "  " + dayLabel(sl.ts)));
      li.appendChild(left);
      li.appendChild(el("span", "pill", sl.manual ? "手动" : "计划"));
      ul.appendChild(li);
    });
  }

  function renderFiles() {
    const box = $("files");
    box.textContent = "";
    $("fileCount").textContent = state.files.length + " 个";
    if (!state.files.length) {
      box.appendChild(el("div", "empty", "配置中没有文件"));
      return;
    }
    const now = Date.now() / 1000;
    state.files.forEach((f) => {
      const row = el("div", "file");
      const name = el("div", "n", f.name);
      if (f.mode === "range") name.appendChild(el("span", "pill", " range"));
      const right = el("div", "r");
      let pill;
      if (f.disabled_until_ts > now) {
        pill = el("span", "pill cool", "冷却中");
        right.appendChild(pill);
        right.appendChild(el("div", "m", "至 " + hm(f.disabled_until_ts)));
      } else {
        pill = el("span", "pill ok", "可用");
        right.appendChild(pill);
        right.appendChild(el("div", "m", "成功 " + f.success_count + " / 失败 " + f.fail_count));
      }
      const meta = el("div", "m");
      meta.textContent = "累计 " + fmtBytes(f.bytes_total) + " · 最近 " + ago(f.last_used_ts);
      row.appendChild(name);
      row.appendChild(right);
      row.appendChild(meta);
      box.appendChild(row);
    });
  }

  function renderRecent() {
    const tb = $("recent");
    tb.textContent = "";
    if (!state.recent.length) {
      const tr = el("tr");
      const td = el("td", "empty", "暂无记录");
      td.colSpan = 6;
      tr.appendChild(td);
      tb.appendChild(tr);
      return;
    }
    state.recent.forEach((sl) => {
      const tr = el("tr");
      const d = new Date(sl.ts * 1000);
      tr.appendChild(el("td", null, pad(d.getMonth() + 1) + "-" + pad(d.getDate()) + " " + hms(sl.ts)));
      tr.appendChild(el("td", null, sl.file || "—"));
      const st = el("td");
      st.appendChild(el("span", "st " + sl.status, statusText[sl.status] || sl.status));
      tr.appendChild(st);
      tr.appendChild(el("td", null, fmtBytes(sl.bytes || 0)));
      tr.appendChild(el("td", null, String(sl.attempts || 0)));
      tr.appendChild(el("td", "msg", sl.error || ""));
      tb.appendChild(tr);
    });
  }

  function logLine(ev, atBottom) {
    const key = ev.ts + "|" + ev.tag + "|" + ev.msg;
    if (logKeys.has(key)) return;
    logKeys.add(key);
    const line = el("div", "line lv-" + (ev.level || "info"));
    line.dataset.key = key;
    line.appendChild(el("span", "ts", hms(ev.ts)));
    line.appendChild(el("span", "tag", "[" + ev.tag + "]"));
    line.appendChild(el("span", "msg", ev.msg));
    logEl.appendChild(line);
    while (logEl.childNodes.length > MAX_LOG) {
      const first = logEl.firstChild;
      if (first.dataset && first.dataset.key) logKeys.delete(first.dataset.key);
      logEl.removeChild(first);
    }
    if (atBottom) logEl.scrollTop = logEl.scrollHeight;
  }

  async function loadEvents() {
    const nearBottom = logEl.scrollHeight - logEl.scrollTop - logEl.clientHeight < 60;
    try {
      const r = await fetch("/api/events?limit=400");
      if (!r.ok) return;
      const evs = await r.json();
      logEl.textContent = "";
      logKeys.clear();
      (evs || []).forEach((ev) => logLine(ev, false));
      if (nearBottom) logEl.scrollTop = logEl.scrollHeight;
    } catch (_) {}
  }

  function openStream() {
    let es;
    try {
      es = new EventSource("/api/events/stream");
    } catch (_) {
      return;
    }
    es.onopen = () => { loadEvents(); };
    es.onmessage = (m) => {
      const nearBottom = logEl.scrollHeight - logEl.scrollTop - logEl.clientHeight < 60;
      try {
        const ev = JSON.parse(m.data);
        logLine(ev, nearBottom);
      } catch (_) {}
    };
    es.onerror = () => {
      // EventSource 会自动重连，这里只兜底刷新状态。
      es.close();
      setTimeout(openStream, 5000);
    };
  }

  async function poll() {
    try {
      const r = await fetch("/api/status", { cache: "no-store" });
      if (r.ok) renderStatus(await r.json());
    } catch (_) {}
  }

  function tickClock() {
    const d = new Date();
    $("clock").textContent = d.toLocaleDateString("zh-CN") + " " +
      pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":" + pad(d.getSeconds());
  }

  async function trigger() {
    const btn = $("triggerBtn");
    btn.disabled = true;
    try {
      const r = await fetch("/api/trigger", { method: "POST" });
      const data = await r.json().catch(() => ({}));
      if (r.ok) {
        toast("已插入手动槽位，马上开始下载");
      } else {
        toast(data.error || "触发失败", true);
      }
    } catch (e) {
      toast("请求失败: " + e.message, true);
    }
    setTimeout(() => { poll(); btn.disabled = false; }, 1200);
  }

  document.addEventListener("DOMContentLoaded", () => {
    logEl = $("log");
    $("triggerBtn").addEventListener("click", trigger);
    tickClock();
    setInterval(tickClock, 1000);
    poll();
    setInterval(poll, 4000);
    initTraffic();
    loadEvents().then(openStream);
  });
})();
