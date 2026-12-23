try { document.documentElement.dataset.theme = localStorage.getItem('kami.desktop-theme') === 'dark' ? 'dark' : 'light' } catch { document.documentElement.dataset.theme = 'light' }
