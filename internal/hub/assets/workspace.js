(() => {
  const one = s => document.querySelector(s);
  const all = s => Array.from(document.querySelectorAll(s));
  function closeMenus(e) {
    for (const menu of all('details[data-popover][open]')) {
      if (!menu.contains(e.target) || e.key === 'Escape') {
        menu.open = false;
        if (e.key === 'Escape') menu.querySelector('summary').focus();
      }
    }
  }
  document.addEventListener('click', closeMenus);
  document.addEventListener('focusin', closeMenus);
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') closeMenus(e);
  });

  // Plain anchor links work without JavaScript. When enhanced, clicking a
  // record updates the evidence column and keeps a linkable selection.
  function activate(list, item, move) {
    for (const link of list.querySelectorAll('[data-row]')) {
      const active = item === link;
      link.setAttribute('aria-current', String(active));
      const target = document.getElementById(link.hash.slice(1));
      target.hidden = !active;
      if (move && active && innerWidth <= 850) target.focus();
    }
  }
  for (const list of all('[data-records]')) {
    const rows = Array.from(list.querySelectorAll('[data-row]'));
    if (!rows.length) continue;
    const select = () => {
      const item = rows.find(r => r.hash === location.hash);
      if (item || !list.querySelector('[aria-current="true"]')) activate(list, item || rows[0], false);
    };
    select();
    window.addEventListener('hashchange', select);
    for (const link of rows) link.addEventListener('click', e => {
      if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      history.replaceState(null, '', link.hash);
      activate(list, link, true);
    });
  }

  const desk = one('[data-workspace]');
  if (!desk) return;
  const choices = one('[data-simulation]');
  const cmd = one('[data-command]');
  const base = cmd.textContent;
  const copy = one('[data-copy]');
  const panel = one('#evidence');
  const tabs = all('[data-tab]');
  const stories = all('[data-inspect]');
  let selected = null;
  const setKey = key => {
    // Preserve query parameters and static file URLs across selection.
    history.replaceState(null, '', location.pathname + location.search + (key ? '#' + key : ''));
  };
  function proof(name) {
    for (const tab of tabs) {
      const active = tab.dataset.tab === name;
      tab.setAttribute('aria-pressed', String(active));
      document.getElementById(tab.getAttribute('aria-controls')).hidden = !active;
    }
  }
  one('.proof-pick').hidden = false;
  for (const tab of tabs) tab.addEventListener('click', () => proof(tab.dataset.tab));

  function inspect(item, move) {
    const id = item?.dataset.inspect;
    const block = id && document.getElementById(id);
    const sections = block?.content?.children;
    if (id && !sections) return;
    selected = item;
    cmd.textContent = block?.dataset.cli || base + (choices ? ' --scenario ' + choices.value : '');
    const note = one('[data-flow-note]');
    if (note) note.hidden = !item;
    for (const control of stories) {
      control.setAttribute('aria-current', String(control.dataset.inspect === id));
    }
    const details = one('[data-selection]');
    details.hidden = !item;
    details.classList.toggle('is-skipped', !!item?.classList.contains('is-skipped'));
    one('[data-summary]').hidden = !!item;
    one('[data-clear]').hidden = !item;
    details.replaceChildren();
    if (item) details.append(sections[0].cloneNode(true));
    for (const [i, name] of ['source', 'tests'].entries()) {
      const extra = one('[data-special-' + name + ']');
      const section = sections?.[i + 1];
      one('[data-usual-' + name + ']').hidden = !!section;
      extra.replaceChildren();
      if (section) extra.append(section.cloneNode(true));
    }
    one('[data-tab="tests"] small').hidden = !!sections?.[2];
    proof(item || !one('#proof-why .record-head') ? 'source' : 'why');
    if (move && item && panel.getBoundingClientRect().top > innerHeight * .8) panel.focus();
  }
  for (const control of stories) control.addEventListener('click', e => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    e.preventDefault();
    setKey(control.dataset.inspect);
    inspect(control, true);
  });
  one('[data-clear]').addEventListener('click', () => {
    const previous = selected;
    setKey('');
    inspect(null, false);
    if (previous) previous.focus();
  });
  function mode(name) {
    for (const btn of all('[data-mode]')) {
      const active = btn.dataset.mode === name;
      btn.setAttribute('aria-pressed', String(active));
      document.getElementById(btn.getAttribute('aria-controls')).hidden = !active;
    }
  }
  if (one('.mode-pick')) {
    one('.mode-pick').hidden = false;
    for (const btn of all('[data-mode]')) btn.addEventListener('click', () => {
      mode(btn.dataset.mode);
      if (selected) { inspect(null, false); setKey(''); }
    });
  }
  function project() {
    const option = choices.selectedOptions[0];
    const skipped = option.dataset.skips.split('\n');
    for (const row of all('[data-site]')) {
      row.classList.toggle('is-skipped', skipped.includes(row.dataset.site));
    }
    one('[data-result] b').textContent = option.dataset.calls;
    one('span[data-condition]').textContent = option.dataset.condition;
    one('[data-alert]').hidden = choices.value !== 'without-repeat';
    for (const q of all('[data-question]')) q.hidden = !q.dataset.question.split(' ').includes(choices.value);
    cmd.textContent = base + ' --scenario ' + choices.value;
    if (selected) inspect(selected, false);
  }
  if (choices) {
    choices.disabled = false;
    choices.addEventListener('change', () => {
      if (selected) { inspect(null, false); setKey(''); }
      project();
      if (choices.value !== 'changed') proof('source');
    });
    project();
  }
  function readHash() {
    const key = location.hash.slice(1);
    const item = stories.find(i => i.dataset.inspect === key);
    if (key.startsWith('step-')) mode('order');
    if (key.startsWith('technical-') || key.startsWith('business-') || key === 'flow-details') {
      const d = one('#flow-details');
      if (d) d.open = true;
    }
    inspect(item || null, false);
  }
  mode('map');
  readHash();
  window.addEventListener('hashchange', readHash);
  if (navigator.clipboard) {
    copy.hidden = false;
    copy.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(cmd.textContent);
        copy.textContent = copy.dataset.done;
        setTimeout(() => {copy.textContent = copy.dataset.label;}, 1800);
      } catch {
        const r = document.createRange();
        r.selectNodeContents(cmd);
        const sel = getSelection();
        sel.removeAllRanges();
        sel.addRange(r);
      }
    });
  }
})();
