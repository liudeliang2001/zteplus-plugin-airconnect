(function () {
  'use strict';

  var $ = function (id) { return document.getElementById(id); };
  var state = null;
  var formDirty = false;
  var pollTimer = null;

  function sdk() { return window.ZTEPlusSDK || null; }

  function notify(msg, tone) {
    var s = sdk();
    if (s && typeof s.toast === 'function') {
      s.toast(msg, tone || 'ok');
      return;
    }
    var meta = $('cfg-meta');
    if (meta) { meta.textContent = msg; }
  }

  function syncHeight() {
    var s = sdk();
    if (s && typeof s.syncHeight === 'function') { s.syncHeight(); }
  }

  function apiReq(path, opts) {
    // 宿主 SDK api() 把以 /api/ 开头的路径当宿主绝对路径直发，必须传相对路径，
    // SDK 才会拼上 /api/v1/rpkg-ui/<id> 前缀转给插件后台。
    var rel = String(path || '').replace(/^\/+/, '');
    var s = sdk();
    if (s && typeof s.api === 'function') {
      return s.api(rel, opts);
    }
    var base = window.location.pathname;
    if (/\.html?$/.test(base)) { base = base.replace(/[^/]*$/, ''); }
    if (base.charAt(base.length - 1) !== '/') { base += '/'; }
    return fetch(base + rel, opts).then(function (r) {
      return r.json().then(function (d) {
        if (!r.ok) { throw new Error((d && d.error) || ('HTTP ' + r.status)); }
        return d;
      });
    });
  }

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) { node.className = cls; }
    if (text !== undefined && text !== null) { node.textContent = String(text); }
    return node;
  }

  function renderSpeakers(speakers) {
    var wrap = $('speakers-wrap');
    wrap.textContent = '';
    if (!Array.isArray(speakers) || speakers.length === 0) {
      wrap.appendChild(el('div', 'empty', '暂未发现局域网 DLNA / Chromecast 音箱。请确认音箱已开机、与路由器在同一局域网且开启 DLNA，等待 10–20 秒或点击右上角「重新扫描」。'));
      return;
    }
    var list = el('div', 'ac-speaker-list');
    speakers.forEach(function (sp) {
      var row = el('div', 'ac-speaker' + (sp.enabled ? '' : ' off'));
      var main = el('div', 'ac-speaker-main');
      var title = el('div', 'ac-speaker-name');
      title.appendChild(el('span', '', sp.name || sp.friendly_name || sp.udn));
      title.appendChild(el('span', 'badge ' + (sp.protocol === 'cast' ? 'violet' : 'teal'), sp.protocol === 'cast' ? 'Chromecast' : 'DLNA'));
      title.appendChild(el('span', 'badge ' + (sp.enabled ? 'green' : 'muted'), sp.enabled ? '已桥接' : '已停用'));
      main.appendChild(title);

      var parts = [];
      if (sp.friendly_name && sp.friendly_name !== sp.name) { parts.push('原名: ' + sp.friendly_name); }
      if (sp.mac) { parts.push('MAC: ' + sp.mac); }
      if (sp.codec) { parts.push('编码: ' + sp.codec); }
      if (sp.latency) { parts.push('延迟: ' + sp.latency); }
      main.appendChild(el('div', 'ac-speaker-meta', parts.join(' · ') || 'UDN: ' + sp.udn));
      row.appendChild(main);

      var actions = el('div', 'row wrap');
      var btnToggle = el('button', 'btn ' + (sp.enabled ? 'ghost' : 'primary'), sp.enabled ? '停用' : '启用');
      btnToggle.type = 'button';
      btnToggle.addEventListener('click', function () {
        toggleSpeaker(sp, !sp.enabled);
      });
      var btnEdit = el('button', 'btn ghost', '重命名 / 调优');
      btnEdit.type = 'button';
      btnEdit.addEventListener('click', function () {
        openEditModal(sp);
      });
      actions.appendChild(btnToggle);
      actions.appendChild(btnEdit);
      row.appendChild(actions);
      list.appendChild(row);
    });
    wrap.appendChild(list);
  }

  function renderState(data) {
    state = data;
    var upnp = (data.engines && data.engines.upnp) || {};
    var cast = (data.engines && data.engines.cast) || {};
    var speakers = Array.isArray(data.speakers) ? data.speakers : [];
    var activeCount = speakers.filter(function (s) { return s.enabled; }).length;

    var badge = $('badge-status');
    if (upnp.running || cast.running) {
      badge.className = 'badge green';
      badge.textContent = '运行中';
    } else if (upnp.last_error || cast.last_error) {
      badge.className = 'badge red';
      badge.textContent = '引擎异常';
    } else {
      badge.className = 'badge amber';
      badge.textContent = '未启用';
    }

    $('m-speakers').textContent = activeCount + ' / ' + speakers.length;
    $('m-upnp').textContent = !upnp.available ? '未内置' : upnp.running ? '运行中' : (upnp.enabled ? '启动中' : '已停用');
    $('m-cast').textContent = !cast.available ? '精简版不含' : cast.running ? '运行中' : (cast.enabled ? '启动中' : '已停用');
    $('m-bind').textContent = data.effective_bind || data.lan_ip || '—';

    renderSpeakers(speakers);

    if (!formDirty && data.config) {
      var cfg = data.config;
      $('f-upnp').checked = !!cfg.enable_upnp;
      $('f-cast').checked = !!cfg.enable_cast && !!cast.available;
      $('f-cast').disabled = !cast.available;
      $('wrap-cast').classList.toggle('disabled', !cast.available);
      $('cast-help').textContent = cast.available
        ? '支持 Google Home / Nest / Chromecast 音频设备'
        : '当前为 DLNA 精简版（仅含 airupnp），如需 Chromecast 请安装完整版';
      $('f-codec').value = cfg.codec || 'mp3:320';
      $('f-latency').value = cfg.latency || '';
      $('f-namefmt').value = cfg.name_format || '';
      $('f-bind').value = cfg.bind_addr || '';
      $('f-ports').value = cfg.port_range || '';
      $('f-drift').checked = !!cfg.drift;
    }

    $('cfg-meta').textContent = '插件 v' + (data.version || '1.0.0') + ' · 上游 AirConnect v' + (data.upstream_version || '1.12.8');
    $('log-box').textContent = Array.isArray(data.logs) && data.logs.length ? data.logs.join('\n') : '暂无日志';
    syncHeight();
  }

  function loadState() {
    return apiReq('/api/state').then(renderState).catch(function (err) {
      notify('读取状态失败: ' + err.message, 'err');
    });
  }

  function toggleSpeaker(sp, enabled) {
    apiReq('/api/device', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        protocol: sp.protocol,
        udn: sp.udn,
        name: sp.name,
        enabled: enabled,
        codec: sp.codec || '',
        latency: sp.latency || ''
      })
    }).then(function () {
      notify((enabled ? '已启用 ' : '已停用 ') + (sp.name || sp.friendly_name), 'ok');
      return loadState();
    }).catch(function (err) {
      notify('保存失败: ' + err.message, 'err');
    });
  }

  function openEditModal(sp) {
    $('d-proto').value = sp.protocol;
    $('d-udn').value = sp.udn;
    $('d-name').value = sp.name || sp.friendly_name || '';
    $('d-codec').value = sp.codec || '';
    $('d-latency').value = sp.latency || '';
    $('edit-modal').hidden = false;
  }

  function closeEditModal() {
    $('edit-modal').hidden = true;
  }

  document.addEventListener('DOMContentLoaded', function () {
    $('cfg-form').addEventListener('input', function () { formDirty = true; });
    $('cfg-form').addEventListener('change', function () { formDirty = true; });

    $('cfg-form').addEventListener('submit', function (e) {
      e.preventDefault();
      var btn = $('btn-save');
      btn.disabled = true;
      var payload = {
        enable_upnp: $('f-upnp').checked,
        enable_cast: !$('f-cast').disabled && $('f-cast').checked,
        codec: $('f-codec').value,
        latency: $('f-latency').value.trim(),
        name_format: $('f-namefmt').value.trim(),
        bind_addr: $('f-bind').value.trim(),
        port_range: $('f-ports').value.trim(),
        drift: $('f-drift').checked
      };
      apiReq('/api/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      }).then(function () {
        formDirty = false;
        notify('配置已保存并重新拉起桥接引擎', 'ok');
        return loadState();
      }).catch(function (err) {
        notify('保存失败: ' + err.message, 'err');
      }).finally(function () {
        btn.disabled = false;
      });
    });

    $('dev-form').addEventListener('submit', function (e) {
      e.preventDefault();
      var btn = $('d-save');
      btn.disabled = true;
      apiReq('/api/device', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          protocol: $('d-proto').value,
          udn: $('d-udn').value,
          name: $('d-name').value.trim(),
          codec: $('d-codec').value,
          latency: $('d-latency').value.trim()
        })
      }).then(function () {
        closeEditModal();
        notify('音箱配置已保存并重载生效', 'ok');
        return loadState();
      }).catch(function (err) {
        notify('保存音箱失败: ' + err.message, 'err');
      }).finally(function () {
        btn.disabled = false;
      });
    });

    $('btn-rescan').addEventListener('click', function () {
      var btn = $('btn-rescan');
      btn.disabled = true;
      apiReq('/api/rescan', { method: 'POST' }).then(function (res) {
        notify((res && res.message) || '已重新扫描局域网音箱', 'ok');
        setTimeout(loadState, 3000);
      }).catch(function (err) {
        notify('扫描失败: ' + err.message, 'err');
      }).finally(function () {
        btn.disabled = false;
      });
    });

    $('btn-refresh').addEventListener('click', loadState);
    $('m-close').addEventListener('click', closeEditModal);
    $('d-cancel').addEventListener('click', closeEditModal);
    $('log-details').addEventListener('toggle', syncHeight);

    loadState();
    pollTimer = setInterval(function () {
      if (!document.hidden && $('edit-modal').hidden) {
        loadState();
      }
    }, 5000);
    window.addEventListener('beforeunload', function () {
      if (pollTimer) { clearInterval(pollTimer); }
    });
  });
})();
