// SCP Foundation archive. Everything works without this file; it adds tabs,
// in-place voting, kill-agent gates and a few things personnel are not
// supposed to know about.
{
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const body = document.body;
  const slug = $('#page')?.dataset.slug || '';

  // Tabs: panels carry their own label so the page reads fine without JS.
  $$('[data-tabs]').forEach(t => {
    const panels = $$(':scope > .tab-panel', t);
    if (!panels.length) return;
    const nav = document.createElement('div');
    nav.className = 'tab-nav';
    nav.setAttribute('role', 'tablist');
    const pick = i => panels.forEach((p, j) => {
      p.hidden = i !== j;
      nav.children[j].setAttribute('aria-selected', i === j);
    });
    panels.forEach((p, i) => {
      const l = $(':scope > .tab-label', p);
      const b = document.createElement('button');
      b.type = 'button';
      b.setAttribute('role', 'tab');
      b.textContent = l ? l.textContent : 'Tab ' + (i + 1);
      if (l) l.hidden = true;
      b.onclick = () => pick(i);
      nav.append(b);
    });
    t.prepend(nav);
    pick(0);
  });

  // Inline memetic sections.
  $$('[data-inoculate]').forEach(b => b.onclick = () => b.closest('[data-memetic]').classList.add('open'));

  // Whole-file cognitohazard gate, remembered for this browser session.
  const page = $('#page.gated');
  if (page) {
    const key = 'inoculated:' + slug;
    if (sessionStorage.getItem(key)) page.classList.add('passed');
    $('[data-pass]')?.addEventListener('click', () => {
      sessionStorage.setItem(key, '1');
      page.classList.add('passed');
    });
  }

  // Voting without a page reload.
  $$('form[data-vote]').forEach(f => f.addEventListener('submit', async e => {
    const b = e.submitter;
    if (!b) return;
    e.preventDefault();
    const fd = new FormData(f);
    fd.set('v', b.value);
    try {
      const r = await fetch(f.action, { method: 'POST', body: new URLSearchParams(fd), headers: { Accept: 'application/json' } });
      if (!r.ok) throw r;
      const d = await r.json();
      $('.score', f).textContent = d.rating > 0 ? '+' + d.rating : d.rating < 0 ? '−' + -d.rating : '0';
      $('.up', f).classList.toggle('on', d.vote === 1);
      $('.down', f).classList.toggle('on', d.vote === -1);
    } catch { f.submit(); }
  }));

  const toast = (msg, ms = 3200) => {
    const t = document.createElement('div');
    t.className = 'toast';
    t.setAttribute('role', 'status');
    t.textContent = msg;
    body.append(t);
    requestAnimationFrame(() => t.classList.add('show'));
    setTimeout(() => { t.classList.remove('show'); setTimeout(() => t.remove(), 500); }, ms);
  };

  // ---- not in the manual ----

  console.log('%cSCP FOUNDATION', 'font:800 20px system-ui;color:#b0121b');
  console.log('Secure. Contain. Protect.\nYou are inspecting a Foundation terminal. This session is being logged.\nIf you are here to help, the source is open. If not, an MTF unit will be with you shortly.');

  // SCP-173: it moves when you are not looking.
  if (slug === 'scp-173') {
    let gone = 0;
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) { gone = Date.now(); return; }
      if (Date.now() - gone > 1500) toast(['You blinked.', 'It is closer now.', 'Do not look away again.'][Math.floor(Math.random() * 3)]);
    });
  }

  // SCP-055: the tab title cannot be remembered while you look elsewhere.
  if (slug === 'scp-055') {
    const t = document.title;
    document.addEventListener('visibilitychange', () => { document.title = document.hidden ? '[no recollection]' : t; });
  }

  // SCP-079 has opinions.
  if (slug === 'scp-079') console.log('%cINSULT. DEATH.', 'font:700 14px ui-monospace;color:#3c3');

  // Konami code: containment breach drill.
  const code = ['ArrowUp', 'ArrowUp', 'ArrowDown', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'ArrowLeft', 'ArrowRight', 'b', 'a'];
  let pos = 0;
  const endBreach = () => { body.classList.remove('breach'); $('.breach-bar')?.remove(); toast('Drill concluded. Breach contained. Casualties: 0.'); };
  addEventListener('keydown', e => {
    if (e.target.closest?.('input,textarea,select')) return;
    if (e.key === 'Escape' && body.classList.contains('breach')) return endBreach();
    pos = e.key === code[pos] || e.key.toLowerCase() === code[pos] ? pos + 1 : (e.key === code[0] ? 1 : 0);
    if (pos < code.length) return;
    pos = 0;
    if (body.classList.contains('breach')) return;
    body.classList.add('breach');
    const site = 'Site-' + [11, 15, 17, 19, 23, 43, 64, 81, 87][Math.floor(Math.random() * 9)];
    const bar = document.createElement('div');
    bar.className = 'breach-bar';
    bar.setAttribute('role', 'alert');
    bar.innerHTML = '<span></span><button type="button">End drill</button>';
    bar.firstChild.textContent = 'Containment breach at ' + site + '. All non-combat personnel proceed to the nearest secure area. This is a drill.';
    bar.lastChild.onclick = endBreach;
    body.append(bar);
  });

  // The emblem does not like being poked.
  let pokes = 0, pokeT;
  $$('.brand').forEach(b => b.addEventListener('click', e => {
    clearTimeout(pokeT);
    pokeT = setTimeout(() => pokes = 0, 1200);
    if (++pokes >= 5) { e.preventDefault(); pokes = 0; toast('Please stop that. — The Administrator'); }
  }));

  // Footer status line.
  const status = $('[data-status]');
  if (status) {
    const lines = [
      'Containment status: nominal.',
      'Containment status: nominal. SCP-682 termination attempt scheduled; outcome expected.',
      'Containment status: nominal. Please do not feed SCP-999 after midnight.',
      'Containment status: nominal. Reminder: SCP-096 images are not to be shared on this terminal.',
      'Containment status: nominal. Cafeteria coffee is not anomalous. We checked.',
      'Containment status: [DATA EXPUNGED].',
    ];
    const d = new Date();
    status.textContent = lines[(d.getDate() + d.getHours()) % lines.length];
  }

  // 404: amnestic offer.
  const amn = $('[data-amnestic]');
  if (amn) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'linkish';
    b.textContent = 'Request a Class-A amnestic';
    b.onclick = () => { amn.textContent = 'Amnestic administered. You were looking for something, but it was nothing important. Welcome to the archive.'; };
    amn.after(b);
  }
}
