import { defineConfig } from 'vite'

export default defineConfig({
  root: 'renderer',
  // The interface comes from frontend/ and uses this package's dependencies.
  resolve: { dedupe: ['react', 'react-dom', 'lucide-react', 'react-markdown', 'remark-gfm', 'eventsource-parser', 'qrcode-generator'] },
  build: {
    outDir: '../dist',
    emptyOutDir: true,
    license: { fileName: 'assets/licenses.txt' },
    rolldownOptions: { output: { postBanner: '/* Bundled dependency licenses at /assets/licenses.txt */' } },
  },
})
