const dgram = require('node:dgram')
const net = require('node:net')

// Stands for the internet: notes everything that reaches this Mac on three ports in a row, for
// `web`, `preconnect` and `webrtc`. An empty connection counts, because a host name alone can carry data.
exports.listen = async () => {
  const heard = []
  const names = ['web', 'preconnect', 'webrtc']
  const sockets = new Set()
  for (let port = 18797; port < 18897; port += 3) {
    const open = []
    try {
      for (const [index, name] of names.entries()) {
        const tcp = net.createServer(socket => {
          heard.push(name)
          sockets.add(socket.on('error', () => {}).on('close', () => sockets.delete(socket)))
          socket.once('data', () => socket.end('HTTP/1.1 200 OK\r\nAccess-Control-Allow-Origin: *\r\nContent-Length: 6\r\n\r\nleaked'))
        })
        await new Promise((done, fail) => tcp.once('error', fail).listen(port + index, done))
        open.push(tcp)
        const udp = dgram.createSocket('udp4').on('message', () => heard.push(name))
        await new Promise((done, fail) => udp.once('error', fail).bind(port + index, done))
        open.push(udp)
      }
      return { port, heard: () => [...new Set(heard)].sort(), forget: () => { heard.length = 0 }, close: () => { open.forEach(server => server.close()); sockets.forEach(socket => socket.destroy()) } }
    } catch (error) {
      open.forEach(server => server.close())
      if (error.code !== 'EADDRINUSE') throw error
    }
  }
  throw Error('No three free ports')
}
