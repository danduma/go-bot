const path = require('node:path')
const { getDefaultConfig } = require('expo/metro-config')
const config = getDefaultConfig(__dirname)
// Share transcript, locale and interaction sources with the existing Web client,
// and the scripts both put into the page of an app.
config.watchFolders = [...config.watchFolders, path.resolve(__dirname, '../frontend/src'), path.resolve(__dirname, '../build/apps/sdk')]
// Shared interaction hooks must use this app's React instance. Do not resolve
// a second Web React (or require Web node_modules) when bundling native code.
config.resolver.extraNodeModules = {
  ...config.resolver.extraNodeModules,
  react: path.resolve(__dirname, 'node_modules/react'),
  // Shared PNGs live beside the Web sources; their generated asset modules
  // must resolve the native registry from this app, just like shared hooks.
  'react-native': path.resolve(__dirname, 'node_modules/react-native'),
}
// Shared Web hooks and symlinked worktrees must use the native renderer's React.
// extraNodeModules is only a fallback and does not override a nearby Web React.
config.resolver.resolveRequest = (context, moduleName, platform) => {
  if (moduleName === 'react' || moduleName.startsWith('react/')) {
    return { type: 'sourceFile', filePath: require.resolve(moduleName, { paths: [__dirname] }) }
  }
  return context.resolveRequest(context, moduleName, platform)
}
module.exports = config
