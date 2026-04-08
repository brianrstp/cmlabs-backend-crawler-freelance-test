const rail = document.getElementById('rail');
const slides = Array.from(document.querySelectorAll('.slide'));
const dotsWrap = document.getElementById('dots');
const menuBtn = document.getElementById('menuBtn');
const mobileMenu = document.getElementById('mobileMenu');
const yearEl = document.getElementById('year');

if (yearEl) yearEl.textContent = new Date().getFullYear();

const DISCORD_CTA_URL = 'https://discord.com/oauth2/authorize?client_id=1446084455994495007';
const VOTE_URLS = {
  topgg: 'https://top.gg/bot/1446084455994495007/vote',
  ranktop: 'https://rank.top/bot/infinite-saga/vote',
  discordbotlist: 'https://discordbotlist.com/bots/infinite-saga/upvote'
};
const TOPUP_URLS = {
  starter: 'https://rank.top/bot/infinite-saga?page=shop',
  adventurer: 'https://discord.gg/DJyvMwxfFH',
  founder: 'soon'
};

const MOBILE_BREAKPOINT = 980;
const SWIPE_LOCK_PX = 8;
const SWIPE_TRIGGER_PX = 56;
const INTERACTIVE_SEL = 'a,button,input,textarea,select,label,[role="button"]';
const NESTED_HORIZONTAL_SEL = '.staff-track';

const isMobile = () => window.matchMedia(`(max-width: ${MOBILE_BREAKPOINT}px)`).matches;
const clamp = (n, lo, hi) => Math.min(hi, Math.max(lo, n));

function $(id) {
  return document.getElementById(id);
}

function setHref(id, href) {
  const el = $(id);
  if (el) el.href = href;
}

['ctaTop', 'ctaMobile', 'ctaHero', 'ctaBottom'].forEach(id => setHref(id, DISCORD_CTA_URL));
setHref('voteTopgg', VOTE_URLS.topgg);
setHref('voteRanktop', VOTE_URLS.ranktop);
setHref('voteDbl', VOTE_URLS.discordbotlist);
setHref('topupStarter', TOPUP_URLS.starter);
setHref('topupAdventurer', TOPUP_URLS.adventurer);
setHref('topupFounder', TOPUP_URLS.founder);

slides.forEach(slide => {
  const bg = slide.dataset.bg;
  const accent = slide.dataset.accent || '#7c5cff';
  slide.style.setProperty('--accent', accent);
  if (bg) slide.style.setProperty('--bgimg', `url("${bg}")`);
});

function scrollToEl(el, behavior = 'smooth') {
  if (!el) return;
  el.scrollIntoView({ behavior, inline: 'start', block: 'nearest' });
}

function activeIndex() {
  const width = Math.max(1, rail.clientWidth);
  return clamp(Math.round(rail.scrollLeft / width), 0, slides.length - 1);
}

function goToIndex(index, behavior = 'smooth') {
  scrollToEl(slides[clamp(index, 0, slides.length - 1)], behavior);
}

function setActive(index) {
  slides.forEach((slide, i) => slide.classList.toggle('is-active', i === index));
  dots.forEach((dot, i) => dot.classList.toggle('is-active', i === index));
  const accent = slides[index]?.dataset.accent || '#7c5cff';
  document.documentElement.style.setProperty('--accent', accent);
}

function closeMobileMenu() {
  if (!mobileMenu || !menuBtn) return;
  mobileMenu.style.display = 'none';
  mobileMenu.setAttribute('aria-hidden', 'true');
  menuBtn.setAttribute('aria-expanded', 'false');
}

if (menuBtn && mobileMenu) {
  menuBtn.addEventListener('click', () => {
    const open = menuBtn.getAttribute('aria-expanded') === 'true';
    menuBtn.setAttribute('aria-expanded', String(!open));
    mobileMenu.style.display = open ? 'none' : 'block';
    mobileMenu.setAttribute('aria-hidden', String(open));
  });

  mobileMenu.addEventListener('click', e => {
    if (e.target.tagName === 'A') closeMobileMenu();
  });

  document.addEventListener('click', e => {
    if (mobileMenu.style.display === 'block' && !mobileMenu.contains(e.target) && !menuBtn.contains(e.target)) {
      closeMobileMenu();
    }
  }, { passive: true });
}

document.querySelectorAll('a[href^="#s"]').forEach(link => {
  link.addEventListener('click', e => {
    const target = document.querySelector(link.getAttribute('href'));
    if (!target) return;
    e.preventDefault();
    scrollToEl(target);
    closeMobileMenu();
  });
});

if (dotsWrap) dotsWrap.innerHTML = '';
const dots = slides.map((slide, i) => {
  const btn = document.createElement('button');
  btn.className = 'dot';
  btn.type = 'button';
  btn.ariaLabel = `Go to slide ${i + 1}`;
  btn.addEventListener('click', () => goToIndex(i));
  dotsWrap?.appendChild(btn);
  return btn;
});

const io = new IntersectionObserver(entries => {
  entries.forEach(entry => {
    if (!entry.isIntersecting) return;
    const idx = slides.indexOf(entry.target);
    if (idx >= 0) setActive(idx);
  });
}, { root: rail, threshold: 0.6 });
slides.forEach(slide => io.observe(slide));

let raf = null;
const pointer = { x: 0.5, y: 0.5 };

function updatePointer(x, y) {
  pointer.x = clamp(x / window.innerWidth, 0, 1);
  pointer.y = clamp(y / window.innerHeight, 0, 1);
}

function tick() {
  raf = null;
  const x = rail.scrollLeft;
  const width = Math.max(1, rail.clientWidth);

  slides.forEach((slide, idx) => {
    const local = (x - idx * width) / width;
    const px = (pointer.x - 0.5) * (isMobile() ? 10 : 18);
    const py = (pointer.y - 0.5) * (isMobile() ? 6 : 10);
    const sx = clamp(local, -1, 1) * -18;
    slide.style.setProperty('--mx', `${px + sx}px`);
    slide.style.setProperty('--my', `${py}px`);
  });
}

function requestTick() {
  if (raf) return;
  raf = requestAnimationFrame(tick);
}

rail.addEventListener('scroll', requestTick, { passive: true });
window.addEventListener('mousemove', e => {
  updatePointer(e.clientX, e.clientY);
  requestTick();
}, { passive: true });
window.addEventListener('touchmove', e => {
  const t = e.touches?.[0];
  if (!t) return;
  updatePointer(t.clientX, t.clientY);
  requestTick();
}, { passive: true });

let lastWheelAt = 0;
rail.addEventListener('wheel', e => {
  if (isMobile() || e.shiftKey) return;
  const verticalDominant = Math.abs(e.deltaY) > Math.abs(e.deltaX);
  if (!verticalDominant) return;
  e.preventDefault();
  const now = Date.now();
  if (now - lastWheelAt < 450) return;
  lastWheelAt = now;
  goToIndex(activeIndex() + (e.deltaY > 0 ? 1 : -1));
}, { passive: false });

let drag = null;

function isFromNestedHorizontal(target) {
  return !!target?.closest?.(NESTED_HORIZONTAL_SEL);
}

function onRailDragStart(x, y, target) {
  if (!isMobile()) return;
  if (target?.closest?.(INTERACTIVE_SEL)) return;
  if (isFromNestedHorizontal(target)) return;

  drag = {
    startX: x,
    startY: y,
    lastX: x,
    startLeft: rail.scrollLeft,
    mode: null,
    snapBackup: rail.style.scrollSnapType || ''
  };

  updatePointer(x, y);
  requestTick();
}

function onRailDragMove(x, y, prevent) {
  if (!drag || !isMobile()) return;

  const dx = x - drag.startX;
  const dy = y - drag.startY;
  drag.lastX = x;
  updatePointer(x, y);

  if (!drag.mode) {
    const ax = Math.abs(dx);
    const ay = Math.abs(dy);
    if (ax < SWIPE_LOCK_PX && ay < SWIPE_LOCK_PX) return;
    drag.mode = ax > ay ? 'x' : 'y';
    if (drag.mode === 'x') rail.style.scrollSnapType = 'none';
  }

  if (drag.mode === 'x') {
    prevent();
    rail.scrollLeft = drag.startLeft - dx;
    requestTick();
  }
}

function onRailDragEnd() {
  if (!drag) return;

  const dx = drag.lastX - drag.startX;
  const current = activeIndex();
  const wasX = drag.mode === 'x';
  rail.style.scrollSnapType = drag.snapBackup;

  if (wasX) {
    if (Math.abs(dx) >= SWIPE_TRIGGER_PX) {
      goToIndex(current + (dx < 0 ? 1 : -1));
    } else {
      goToIndex(current);
    }
  }

  drag = null;
  requestTick();
}

if ('PointerEvent' in window) {
  rail.addEventListener('pointerdown', e => onRailDragStart(e.clientX, e.clientY, e.target), { passive: true });
  rail.addEventListener('pointermove', e => {
    if (!drag) return;
    onRailDragMove(e.clientX, e.clientY, () => e.preventDefault());
  }, { passive: false });
  rail.addEventListener('pointerup', onRailDragEnd, { passive: true });
  rail.addEventListener('pointercancel', onRailDragEnd, { passive: true });
}

rail.addEventListener('touchstart', e => {
  const t = e.touches?.[0];
  if (!t) return;
  onRailDragStart(t.clientX, t.clientY, e.target);
}, { passive: true });

rail.addEventListener('touchmove', e => {
  const t = e.touches?.[0];
  if (!t || !drag) return;
  onRailDragMove(t.clientX, t.clientY, () => e.preventDefault());
}, { passive: false });

rail.addEventListener('touchend', onRailDragEnd, { passive: true });
rail.addEventListener('touchcancel', onRailDragEnd, { passive: true });

window.addEventListener('resize', () => {
  goToIndex(activeIndex(), 'auto');
  requestTick();
}, { passive: true });

document.addEventListener('keydown', e => {
  if (e.key === 'ArrowRight' || e.key === 'ArrowDown') goToIndex(activeIndex() + 1);
  if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') goToIndex(activeIndex() - 1);
});

function bindHorizontalDrag(scroller) {
  if (!scroller) return;

  let localDrag = null;

  const start = (x, y, target) => {
    if (!isMobile()) return;
    if (target?.closest?.(INTERACTIVE_SEL)) return;
    localDrag = {
      startX: x,
      startY: y,
      startLeft: scroller.scrollLeft,
      mode: null
    };
  };

  const move = (x, y, prevent) => {
    if (!localDrag || !isMobile()) return;

    const dx = x - localDrag.startX;
    const dy = y - localDrag.startY;

    if (!localDrag.mode) {
      const ax = Math.abs(dx);
      const ay = Math.abs(dy);
      if (ax < SWIPE_LOCK_PX && ay < SWIPE_LOCK_PX) return;
      localDrag.mode = ax > ay ? 'x' : 'y';
    }

    if (localDrag.mode === 'x') {
      prevent();
      scroller.scrollLeft = localDrag.startLeft - dx;
    }
  };

  const end = () => {
    localDrag = null;
  };

  if ('PointerEvent' in window) {
    scroller.addEventListener('pointerdown', e => start(e.clientX, e.clientY, e.target), { passive: true });
    scroller.addEventListener('pointermove', e => {
      if (!localDrag) return;
      move(e.clientX, e.clientY, () => e.preventDefault());
    }, { passive: false });
    scroller.addEventListener('pointerup', end, { passive: true });
    scroller.addEventListener('pointercancel', end, { passive: true });
  }

  scroller.addEventListener('touchstart', e => {
    const t = e.touches?.[0];
    if (!t) return;
    start(t.clientX, t.clientY, e.target);
  }, { passive: true });

  scroller.addEventListener('touchmove', e => {
    const t = e.touches?.[0];
    if (!t || !localDrag) return;
    move(t.clientX, t.clientY, () => e.preventDefault());
  }, { passive: false });

  scroller.addEventListener('touchend', end, { passive: true });
  scroller.addEventListener('touchcancel', end, { passive: true });
}

async function initStaffSlider() {
  const staffTrack = $('staff-slider');
  const prevBtn = $('staff-prev');
  const nextBtn = $('staff-next');
  if (!staffTrack) return;

  try {
    const response = await fetch('api/get_staff.php');
    if (!response.ok) throw new Error('Network error');

    const data = await response.json();
    staffTrack.innerHTML = '';

    if (!Array.isArray(data) || data.length === 0) {
      staffTrack.innerHTML = '<p class="loading-state">No staff found.</p>';
      return;
    }

    data.forEach(user => {
      const card = document.createElement('div');
      card.className = 'staff-card';

      const isOwner = Boolean(user.is_owner);
      const crown = isOwner ? '<span class="owner-crown">👑 Owner</span>' : '';
      const avatar = user.avatar || 'https://cdn.discordapp.com/embed/avatars/0.png';

      card.innerHTML = `
        <div class="staff-avatar-wrapper">
          <img class="staff-avatar" src="${avatar}" alt="${user.username || 'Staff'}" loading="lazy">
          ${crown}
        </div>
        <p class="staff-name">${user.username || 'Unknown'}</p>
        <p class="staff-role">${user.description ?? 'Staff Member'}</p>
      `;

      staffTrack.appendChild(card);
    });

    if (prevBtn && nextBtn) {
      const scrollAmount = 234;
      prevBtn.addEventListener('click', () => {
        staffTrack.scrollBy({ left: -scrollAmount, behavior: 'smooth' });
      });
      nextBtn.addEventListener('click', () => {
        staffTrack.scrollBy({ left: scrollAmount, behavior: 'smooth' });
      });
    }

    bindHorizontalDrag(staffTrack);
  } catch (error) {
    console.error('Staff load failed:', error);
    staffTrack.innerHTML = '<p class="loading-state">Failed to load team. Please refresh.</p>';
  }
}

setActive(0);
requestTick();
initStaffSlider();
