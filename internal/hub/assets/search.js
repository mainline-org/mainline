(function(){
  var index = null;
  var input = document.getElementById('hub-search');
  var results = document.getElementById('hub-search-results');
  if (!input || !results) return;

  // Resolve root path from the stylesheet link (which already has the correct prefix).
  var rootPath = '';
  var link = document.querySelector('link[rel="stylesheet"]');
  if (link) {
    var href = link.getAttribute('href');
    rootPath = href.replace('assets/style.css', '');
  }

  function loadIndex(cb) {
    if (index) return cb(index);
    // Try inline data first (works with file:// protocol)
    if (window.__searchIndex) {
      index = window.__searchIndex;
      return cb(index);
    }
    // Fallback: XHR (works when served over http)
    var xhr = new XMLHttpRequest();
    xhr.open('GET', rootPath + 'data/search_index.json');
    xhr.onload = function() {
      if (xhr.status === 200 || xhr.status === 0) {
        try {
          index = JSON.parse(xhr.responseText);
          cb(index);
        } catch(e) {}
      }
    };
    xhr.onerror = function() {
      // file:// XHR blocked — try loading via script tag
      var s = document.createElement('script');
      s.src = rootPath + 'data/search_index.js';
      s.onload = function() {
        if (window.__searchIndex) {
          index = window.__searchIndex;
          cb(index);
        }
      };
      document.head.appendChild(s);
    };
    xhr.send();
  }

  var zh = document.documentElement.lang === 'zh';
  var labels = zh
    ? { pull: 'PR', flow: '流程', symbol: '函数', state: '状态', component: '组件', rule: '规则', intent: '决策记录', source: '所选版本', file: '文件历史', constraint: '约束', external: '外部贡献' }
    : { pull: 'PR', flow: 'Flow', symbol: 'Symbol', state: 'State', component: 'Component', rule: 'Rule', intent: 'Intent', source: 'Source', file: 'File history', constraint: 'Guard', external: 'Contribution' };
  function search(q, entries) {
    var query = q.toLowerCase().trim();
    var terms = query.split(/\s+/).filter(Boolean);
    var scored = [];
    if (!terms.length) return scored;
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i];
      var title = e.title.toLowerCase();
      var text = e.text.toLowerCase();
      var aliases = (e.aliases || []).map(function(x) {return x.toLowerCase();});
      var haystack = title + ' ' + text + ' ' + aliases.join(' ');
      if (!terms.every(function(word) { return haystack.indexOf(word) !== -1; })) continue;
      var score = title === query ? 100 : title.startsWith(query) ? 70 : title.includes(query) ? 50 : text === query ? 45 : 0;
      if (aliases.indexOf(query) >= 0) score += 110;
      if (e.type === 'flow') score += 15;
      if (e.type === 'pull') score += 18;
      if (e.type === 'intent') score += 8;
      if (e.type === 'rule') score += 12;
      var target = e.targets && Object.hasOwn(e.targets,query) && e.targets[query];
      scored.push({entry: e, score: score, target: target});
    }
    scored.sort(function(a,b){return b.score-a.score;});
    return scored.slice(0,20);
  }

  function close() {
    results.style.display = 'none';
    input.setAttribute('aria-expanded', 'false');
  }
  function render(matches) {
    results.replaceChildren();
    if (!matches.length) {
      var empty = document.createElement('div');
      empty.className = 'search-empty';
      empty.textContent = zh ? '没有匹配结果' : 'No results found';
      results.append(empty);
    }
    matches.forEach(function(match) {
      var e = match.entry;
      var a = document.createElement('a');
      a.className = 'search-hit';
      a.href = (document.body.dataset.languageRoot || '') + e.url + (match.target ? '#' + match.target : '');
      var kind = document.createElement('span');
      kind.textContent = labels[e.type] || e.type;
      var title = document.createElement('span');
      title.textContent = e.title;
      a.append(kind, title);
      a.addEventListener('click', close);
      results.append(a);
    });
    results.style.display = 'block';
    input.setAttribute('aria-expanded', 'true');
  }

  function update() {
    var q = input.value.trim();
    if (!q) { close(); return; }
    loadIndex(function(idx) { if (q === input.value.trim()) render(search(q, idx)); });
  }
  input.addEventListener('input', update);
  input.addEventListener('focus', update);
  document.addEventListener('keydown', function(e) {
    if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey && !e.target.closest('textarea, input, select, [contenteditable]')) {
      e.preventDefault();
      input.focus();
      return;
    }
    if (!results.contains(e.target) && e.target !== input) return;
    if (e.key === 'Escape') { input.focus(); close(); return; }
    if (input.getAttribute('aria-expanded') !== 'true') return;
    var links = Array.from(results.querySelectorAll('a'));
    if (e.target === input && e.key === 'Enter' && links[0]) { e.preventDefault(); links[0].click(); }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      var pos = links.indexOf(e.target) + (e.key === 'ArrowDown' ? 1 : -1);
      (links[pos] || input).focus();
    }
  });
  document.addEventListener('focusin', function(e) {
    if (!results.contains(e.target) && e.target !== input) close();
  });
  document.addEventListener('click', function(e) {
    if (!results.contains(e.target) && e.target !== input) close();
  });

  // Copy-to-clipboard for CLI command blocks.
  document.addEventListener('click', function(e) {
    var pre = e.target.closest('section.commands pre');
    if (!pre) return;
    var text = pre.textContent;
    if (navigator.clipboard) {
      navigator.clipboard.writeText(text);
      pre.classList.add('copied');
      setTimeout(function() { pre.classList.remove('copied'); }, 1200);
    }
  });
})();
