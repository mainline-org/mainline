(() => {
  const preview = document.querySelector('.system-overview');
  if (!preview) return;
  const buttons = Array.from(preview.querySelectorAll('[data-architecture-impact]'));
  const nodes = Array.from(preview.querySelectorAll('[data-system-node]'));
  for (const button of buttons) {
    button.addEventListener('click', () => {
      const on = button.getAttribute('aria-pressed') !== 'true';
      const targets = new Set(on ? button.dataset.architectureImpact.split(' ') : []);
      for (const other of buttons) other.setAttribute('aria-pressed', String(on && other === button));
      for (const node of nodes) node.classList.toggle('system-node-changed', targets.has(node.dataset.systemNode));
    });
  }
})();
