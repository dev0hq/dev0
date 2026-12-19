(function () {
  var allowed = ['system', 'dark', 'light'];
  try {
    var raw = localStorage.getItem('dev0-theme') || 'system';
    var pref = allowed.indexOf(raw) !== -1 ? raw : 'system';
    var dark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    document.documentElement.dataset.resolvedTheme =
      pref === 'system' ? (dark ? 'dark' : 'light') : pref;
  } catch (e) {
    document.documentElement.dataset.resolvedTheme = 'dark';
  }
})();
