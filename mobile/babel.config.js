module.exports = api => {
  api.cache(true)
  // Expo keeps its preset in its own dependencies.
  const preset = require.resolve('babel-preset-expo', { paths: [require.resolve('expo/package.json')] })
  return { presets: [preset], plugins: ['./plugins/babel-theme-colors'] }
}
