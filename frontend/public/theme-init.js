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
      var lin = function (hexPair) {
        var c = parseInt(hexPair, 16) / 255;
        return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
      };
      var lum = function (hex) {
        return 0.2126 * lin(hex.slice(1, 3)) + 0.7152 * lin(hex.slice(3, 5)) + 0.0722 * lin(hex.slice(5, 7));
      };
      var ratio = function (l1, l2) {
        return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
      };
      var aLum = lum(accent);
      var darkInk = '#16130e';
      var lightInk = '#fcfbf8';
      root.style.setProperty(
        '--accent-ink',
        ratio(aLum, lum(darkInk)) >= ratio(aLum, lum(lightInk)) ? darkInk : lightInk,
      );
    }
  } catch (_e) {
    document.documentElement.dataset.resolvedTheme = 'dark';
  }
})();
