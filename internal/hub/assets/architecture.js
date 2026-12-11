(() => {
  function openRelationship() {
    const target = document.getElementById(location.hash.slice(1));
    if (!target) return;
    const details = target.matches('details') ? target : target.querySelector('details');
    if (details) details.open = true;
  }
  openRelationship();
  window.addEventListener('hashchange', openRelationship);
  const preview = document.querySelector('.system-overview');
  if (!preview) return;
  const buttons = Array.from(preview.querySelectorAll('[data-architecture-impact]'));
  const nodes = Array.from(preview.querySelectorAll('[data-system-node]'));
  const edges = Array.from(preview.querySelectorAll('[data-system-edge]'));
  for (const button of buttons) {
    button.addEventListener('click', () => {
      const on = button.getAttribute('aria-pressed') !== 'true';
      const targets = new Set(on ? button.dataset.architectureImpact.split(' ') : []);
      for (const other of buttons) other.setAttribute('aria-pressed', String(on && other === button));
      for (const node of nodes) node.classList.toggle('system-node-changed', targets.has(node.dataset.systemNode));
      for (const edge of edges) {
        edge.classList.toggle('system-edge-highlight', edge.dataset.systemEdge.split(' ').some(id => targets.has(id)));
      }
    });
  }
})();
