try { document.documentElement.dataset.theme = localStorage.getItem('kami.web-theme') === 'dark' ? 'dark' : 'light' } catch { document.documentElement.dataset.theme = 'light' }
