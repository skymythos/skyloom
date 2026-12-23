// 运行时页面装饰与 Console 无关，使用隔离样式避免改变被操作页面的布局。
export async function mark(page, { label, x, y, box, state = 'working', workingLifetime = 15000 }) {
  await page.evaluate(({ label, x, y, box, state, workingLifetime }) => {
    const id = '__fusion_browser_action_overlay__';
    let host = document.getElementById(id);
    const isNew = !host;
    if (!host) {
      host = document.createElement('div');
      host.id = id;
      host.setAttribute('aria-hidden', 'true');
      host.style.cssText = 'all:initial;position:fixed;inset:0;z-index:2147483647;pointer-events:none';
      const shadow = host.attachShadow({ mode: 'open' });
      const style = document.createElement('style');
      style.textContent = `:host{pointer-events:none}.cursor,.ring,.box,.status{position:fixed;pointer-events:none;box-sizing:border-box}.cursor{width:14px;height:14px;border-radius:50%;background:#2684ff;border:2px solid white;box-shadow:0 0 5px #222;transition:transform .16s ease}.box{border:2px solid #2684ff;border-radius:4px;background:#2684ff20}.ring{width:32px;height:32px;border:3px solid #2684ff;border-radius:50%;opacity:0}.ring.done{animation:ripple .6s ease-out}.status{top:12px;right:12px;border-radius:5px;background:#17304b;color:white;padding:6px 10px;font:13px sans-serif}.status.failed{background:#a32929}@keyframes ripple{from{transform:translate(-50%,-50%) scale(.4);opacity:1}to{transform:translate(-50%,-50%) scale(1.6);opacity:0}}@media(prefers-reduced-motion:reduce){.cursor{transition:none}.ring.done{animation:none;opacity:1}}`;
      shadow.append(style);
      for (const cls of ['box', 'cursor', 'ring', 'status']) {
        const el = document.createElement('div'); el.className = cls; shadow.append(el);
      }
      document.documentElement.append(host);
    }
    clearTimeout(host._fusionTimer);
    const shadow = host.shadowRoot;
    const cursor = shadow.querySelector('.cursor');
    const ring = shadow.querySelector('.ring');
    const outline = shadow.querySelector('.box');
    const status = shadow.querySelector('.status');
    const hasPoint = Number.isFinite(x) && Number.isFinite(y);
    cursor.style.display = ring.style.display = hasPoint ? 'block' : 'none';
    if (hasPoint) {
      if (isNew) {
        cursor.style.transform = `translate(${x - 37}px,${y - 27}px)`;
        requestAnimationFrame(() => requestAnimationFrame(() => { cursor.style.transform = `translate(${x - 7}px,${y - 7}px)`; }));
      } else cursor.style.transform = `translate(${x - 7}px,${y - 7}px)`;
      ring.style.left = `${x}px`; ring.style.top = `${y}px`;
    }
    outline.style.display = box ? 'block' : 'none';
    if (box) {
      outline.style.left = `${box.x}px`; outline.style.top = `${box.y}px`;
      outline.style.width = `${box.width}px`; outline.style.height = `${box.height}px`;
    }
    ring.className = `ring${state === 'done' ? ' done' : ''}`;
    status.className = `status${state === 'failed' ? ' failed' : ''}`;
    status.textContent = label;
    host._fusionTimer = setTimeout(() => host.remove(), state === 'working' ? workingLifetime : 800);
  }, { label, x, y, box, state, workingLifetime });
}
