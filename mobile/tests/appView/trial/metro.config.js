const { getDefaultConfig } = require('expo/metro-config')
const fs = require('node:fs')
const path = require('node:path')

const config = getDefaultConfig(__dirname)
// The module is a link to the real one, which finds its packages here.
config.watchFolders = [fs.realpathSync(path.join(__dirname, 'modules/app-view'))]
config.resolver.nodeModulesPaths = [path.join(__dirname, 'node_modules')]
module.exports = config
