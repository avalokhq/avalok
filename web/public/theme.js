// Apply the saved theme before first paint (no light/dark flash). A file, not an inline
// script, so the Content-Security-Policy can forbid inline scripts.
;(function () {
  var t = localStorage.getItem('avalok-theme') || 'dark'
  if (t === 'auto') t = matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  document.documentElement.classList.add(t)
})()
