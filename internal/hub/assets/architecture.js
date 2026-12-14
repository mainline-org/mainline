(() => {
  const one = selector => document.querySelector(selector);
  const all = selector => Array.from(document.querySelectorAll(selector));
  const tabs = all('[data-switch]');
  const panel = one('.active-step');

  function switchView(id) {
    for (const tab of tabs) {
      const active = tab.dataset.switch === id;
      tab.setAttribute('aria-pressed', String(active));
      document.getElementById(tab.dataset.switch).hidden = !active;
    }
    if (panel) panel.hidden = true;
  }
  if (tabs.length) {
    one('.view-switch').hidden = false;
    switchView(location.hash.startsWith('#technical') ? 'technical' : 'business');
    for (const tab of tabs) tab.addEventListener('click', () => switchView(tab.dataset.switch));
    for (const step of all('.flow-step')) {
      step.addEventListener('toggle', () => {
        if (!step.open) {
          if (panel.dataset.active === step.id) panel.hidden = true;
          return;
        }
        for (const other of all('.flow-step[open]')) if (step !== other) other.open = false;
        const detail = one('[data-step-detail]');
        const label = document.createElement('p');
        label.textContent = step.querySelector('summary > span:last-child').textContent.trim().replace(/\s+/g, ' ');
        detail.replaceChildren(label, step.querySelector('.step-refs').cloneNode(true));
        panel.dataset.active = step.id;
        panel.hidden = false;
      });
    }
  }

  const filter = one('[data-filter]');
  const select = one('[data-flow-filter]');
  const rows = all('[data-filter-row]');
  if (filter && rows.length) {
    filter.parentElement.hidden = false;
    const texts = rows.map(row => row.textContent.toLowerCase());
    const update = () => {
      const terms = filter.value.toLowerCase().split(/\s+/).filter(Boolean);
      let count = 0;
      rows.forEach((row, i) => {
        const relevant = !select || !select.value || row.dataset.flows.split(' ').includes(select.value);
        row.hidden = !relevant || !terms.every(term => texts[i].includes(term));
        if (!row.hidden) count++;
      });
      one('[data-count]').textContent = count + ' / ' + rows.length;
    };
    filter.addEventListener('input', update);
    if (select) {
      select.hidden = false;
      const query = new URLSearchParams(location.search).get('flow');
      for (const option of select.options) if (option.dataset.id === query) select.value = option.value;
      select.addEventListener('change', update);
    }
    update();
  }

  function followAnchor() {
    const target = document.getElementById(location.hash.slice(1));
    if (!target) return;
    if (target.hidden && target.hasAttribute('data-filter-row')) {
      filter.value = '';
      if (select) select.value = '';
      filter.dispatchEvent(new Event('input'));
    }
    if (target.closest('.flow-panel')) switchView(target.closest('.flow-panel').id);
    for (let ancestor = target.parentElement; ancestor; ancestor = ancestor.parentElement) {
      if (ancestor.matches('details')) ancestor.open = true;
    }
    const details = target.matches('details') ? target : target.querySelector(':scope > details');
    if (details) details.open = true;
    if (target.matches('[data-filter-row], details, .source-symbol, .source-files li')) target.scrollIntoView({block:'start'});
  }
  followAnchor();
  window.addEventListener('hashchange', followAnchor);

  // Emphasize direct neighbors without moving the graph or changing links.
  for (const graph of all('.system-diagram')) {
    const nodes = Array.from(graph.querySelectorAll('[data-system-node]'));
    const edges = Array.from(graph.querySelectorAll('[data-endpoints]'));
    function focusNode(id) {
      const visible = new Set([id]);
      for (const edge of edges) {
        const ends = edge.dataset.endpoints.split(' ');
        const related = ends.includes(id);
        if (related) ends.forEach(item => visible.add(item));
        edge.classList.toggle('subdued', !!id && !related);
      }
      for (const node of nodes) node.classList.toggle('subdued', !!id && !visible.has(node.dataset.systemNode));
    }
    for (const node of nodes) {
      for (const event of ['focus', 'mouseenter']) node.addEventListener(event, () => focusNode(node.dataset.systemNode));
      for (const event of ['blur', 'mouseleave']) node.addEventListener(event, () => focusNode(''));
    }
  }
  const buttons = all('[data-architecture-impact]');
  for (const button of buttons) {
    button.addEventListener('click', () => {
      const on = button.getAttribute('aria-pressed') !== 'true';
      const targets = new Set(on ? button.dataset.architectureImpact.split(' ') : []);
      for (const other of buttons) other.setAttribute('aria-pressed', String(on && other === button));
      for (const node of all('[data-system-node]')) node.classList.toggle('system-node-changed', targets.has(node.dataset.systemNode));
      for (const edge of all('[data-system-edge]')) {
        edge.classList.toggle('system-edge-highlight', edge.dataset.systemEdge.split(' ').some(id => targets.has(id)));
      }
      if (on) {
        const mobile = one('.system-mobile .system-node-changed, .system-mobile .system-edge-highlight');
        const target = mobile?.offsetWidth ? mobile : one('.system-diagram-scroll');
        target?.scrollIntoView({block:'nearest'});
      }
    });
  }
})();
