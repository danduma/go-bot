// Wraps colour literals in the app's own source with tone() from src/theme.ts,
// which gives every screen a dark theme without a second set of styles.
// Media viewers stay black, and boxShadow strings are left alone.
const path = require('path')
const color = /^(#[0-9a-f]{3}|#[0-9a-f]{6}|#[0-9a-f]{8}|rgba?\([\d\s.,]+\)|white|black)$/i
const skipped = /(^|[\\/])(theme|darkColor|ImageViewer|ChatVideo|VideoViewport|spaceMedia)\.tsx?$/
const root = path.resolve(__dirname, '..')

module.exports = function themeColors({ types: t }) {
  const applies = file => {
    const relative = path.relative(root, file || '')
    return (relative === 'App.tsx' || relative.startsWith('src' + path.sep)) && !skipped.test(relative)
  }
  return {
    name: 'theme-colors',
    visitor: {
      Program: {
        enter(program, state) {
          state.applies = applies(state.filename)
          if (!state.applies) return
          state.theme = program.scope.generateUidIdentifier('theme')
          let used = false
          program.traverse({
            StringLiteral(literal) {
              if (!color.test(literal.node.value)) return
              const { parent, key } = literal
              if (t.isImportDeclaration(parent) || t.isTSLiteralType(parent) || t.isBinaryExpression(parent) || (t.isObjectProperty(parent) && (key === 'key' || parent.key.name === 'shadowColor'))) return
              const call = t.callExpression(t.memberExpression(t.cloneNode(state.theme), t.identifier('tone')), [t.stringLiteral(literal.node.value)])
              used = true
              literal.replaceWith(t.isJSXAttribute(parent) ? t.jsxExpressionContainer(call) : call)
              literal.skip()
            },
          })
          if (used) {
            const from = path.relative(path.dirname(state.filename), path.join(root, 'src', 'theme')).split(path.sep).join('/')
            program.unshiftContainer('body', t.importDeclaration([t.importNamespaceSpecifier(state.theme)], t.stringLiteral(from.startsWith('.') ? from : './' + from)))
          }
        },
      },
    },
  }
}
