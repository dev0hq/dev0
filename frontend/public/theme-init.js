(function () {
  var allowed = ['system', 'dark', 'light'];
  try {
    var root = document.documentElement;
    var raw = localStorage.getItem('dev0-theme') || 'system';
    var pref = allowed.indexOf(raw) !== -1 ? raw : 'system';
    var dark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    root.dataset.resolvedTheme = pref === 'system' ? (dark ? 'dark' : 'light') : pref;
    var density = localStorage.getItem('dev0-density');
    if (density === 'compact' || density === 'comfortable') {
      root.dataset.density = density;
    }
    var fontSize = parseInt(localStorage.getItem('dev0-font-size') || '', 10);
    if (!isNaN(fontSize) && fontSize >= 12 && fontSize <= 18) {
      root.style.setProperty('--ui-font-size', fontSize + 'px');
    }
    var accent = localStorage.getItem('dev0-accent') || '';
    if (/^#[0-9a-fA-F]{6}$/.test(accent)) {
      root.style.setProperty('--accent', accent);
    }
  } catch (_e) {
    document.documentElement.dataset.resolvedTheme = 'dark';
  }
})();
