import Foundation
import Network
import XCTest
import Darwin

// Compile the production transport, not a mock of Apple's socket behavior.
final class OAuthLoopbackListenerTests: XCTestCase {
  let queue = DispatchQueue(label: "oauth-listener-tests")

  func start(port: UInt16 = 0) throws -> NWListener {
    let listener = try OAuthLoopbackTransport.makeListener(port: port) { connection in
      connection.start(queue: self.queue)
      connection.send(content: Data("kami-loopback-test".utf8), completion: .contentProcessed { _ in connection.cancel() })
    }
    let ready = expectation(description: "listener ready")
    listener.stateUpdateHandler = { state in
      switch state {
      case .ready: ready.fulfill()
      case .failed(let error): XCTFail("Listener failed: \(error)"); ready.fulfill()
      default: break
      }
    }
    listener.start(queue: queue)
    wait(for: [ready], timeout: 5)
    return listener
  }

  func stop(_ listener: NWListener) {
    let cancelled = expectation(description: "listener cancelled")
    listener.stateUpdateHandler = { if case .cancelled = $0 { cancelled.fulfill() } }
    listener.cancel()
    wait(for: [cancelled], timeout: 5)
  }

  func connect(host: String, port: NWEndpoint.Port, succeeds: Bool) {
    // Raw TCP bypasses system HTTP/SOCKS proxies, which can otherwise report
    // their own connection as ready before reaching this listener.
    let ipv6 = host.contains(":")
    let descriptor = socket(ipv6 ? AF_INET6 : AF_INET, SOCK_STREAM, 0)
    XCTAssertGreaterThanOrEqual(descriptor, 0)
    defer { close(descriptor) }
    _ = fcntl(descriptor, F_SETFL, O_NONBLOCK)
    let result: Int32
    if ipv6 {
      var address = sockaddr_in6()
      address.sin6_len = UInt8(MemoryLayout<sockaddr_in6>.size)
      address.sin6_family = sa_family_t(AF_INET6)
      address.sin6_port = port.rawValue.bigEndian
      XCTAssertEqual(inet_pton(AF_INET6, host, &address.sin6_addr), 1)
      result = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.connect(descriptor, $0, socklen_t(MemoryLayout<sockaddr_in6>.size)) }
      }
    } else {
      var address = sockaddr_in()
      address.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
      address.sin_family = sa_family_t(AF_INET)
      address.sin_port = port.rawValue.bigEndian
      XCTAssertEqual(inet_pton(AF_INET, host, &address.sin_addr), 1)
      result = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.connect(descriptor, $0, socklen_t(MemoryLayout<sockaddr_in>.size)) }
      }
    }
    var connected = result == 0
    if result < 0 && errno == EINPROGRESS {
      var event = pollfd(fd: descriptor, events: Int16(POLLOUT), revents: 0)
      if poll(&event, 1, 2000) > 0 {
        var error: Int32 = 0
        var length = socklen_t(MemoryLayout<Int32>.size)
        connected = getsockopt(descriptor, SOL_SOCKET, SO_ERROR, &error, &length) == 0 && error == 0
      }
    }
    // A VPN can accept arbitrary TCP handshakes. Verify that this listener,
    // rather than the proxy, actually answered the connection.
    var answered = false
    if connected {
      var event = pollfd(fd: descriptor, events: Int16(POLLIN), revents: 0)
      if poll(&event, 1, 2000) > 0 {
        var bytes = [UInt8](repeating: 0, count: 128)
        let count = recv(descriptor, &bytes, bytes.count, 0)
        answered = count > 0 && String(decoding: bytes.prefix(max(0, count)), as: UTF8.self) == "kami-loopback-test"
      }
    }
    XCTAssertEqual(answered, succeeds, "Unexpected listener response at \(host):\(port)")
  }

  func testLocalhostAcceptsBothIPFamiliesAndCanRestart() throws {
    let listener = try start()
    let port = try XCTUnwrap(listener.port)
    connect(host: "127.0.0.1", port: port, succeeds: true)
    connect(host: "::1", port: port, succeeds: true)
    stop(listener)
    let retry = try start(port: port.rawValue)
    connect(host: "::1", port: port, succeeds: true)
    connect(host: "127.0.0.1", port: port, succeeds: true)
    stop(retry)
  }

  func testAnotherActiveListenerStillFailsWithPortInUse() throws {
    let first = try start()
    defer { stop(first) }
    let port = try XCTUnwrap(first.port)
    let second = try OAuthLoopbackTransport.makeListener(port: port.rawValue) { $0.cancel() }
    let failed = expectation(description: "real port conflict")
    second.stateUpdateHandler = { state in
      switch state {
      case .failed(let error):
        XCTAssertEqual(error, NWError.posix(.EADDRINUSE)); failed.fulfill()
      case .ready: XCTFail("Two active receivers must not share a port"); failed.fulfill()
      default: break
      }
    }
    second.start(queue: queue)
    wait(for: [failed], timeout: 5)
    second.cancel()
    connect(host: "127.0.0.1", port: port, succeeds: true)
  }

  func testDoesNotAcceptNonLoopbackConnections() throws {
    let listener = try start()
    defer { stop(listener) }
    let port = try XCTUnwrap(listener.port)
    var interfaces: UnsafeMutablePointer<ifaddrs>?
    XCTAssertEqual(getifaddrs(&interfaces), 0)
    defer { freeifaddrs(interfaces) }
    var current = interfaces
    var checked = 0
    while let entry = current {
      defer { current = entry.pointee.ifa_next }
      guard let address = entry.pointee.ifa_addr,
        address.pointee.sa_family == UInt8(AF_INET),
        entry.pointee.ifa_flags & UInt32(IFF_UP) != 0,
        entry.pointee.ifa_flags & UInt32(IFF_LOOPBACK) == 0 else { continue }
      var host = [CChar](repeating: 0, count: Int(NI_MAXHOST))
      guard getnameinfo(address, socklen_t(address.pointee.sa_len), &host, socklen_t(host.count), nil, 0, NI_NUMERICHOST) == 0 else { continue }
      connect(host: String(cString: host), port: port, succeeds: false)
      checked += 1
    }
    if checked == 0 { throw XCTSkip("No active non-loopback IPv4 interface") }
  }
}

#if os(macOS)
@main enum OAuthLoopbackTestRunner {
  static func main() {
    let suite = XCTestSuite(forTestCaseClass: OAuthLoopbackListenerTests.self)
    suite.run()
    guard let result = suite.testRun, result.executionCount == 3, !result.hasBeenSkipped,
      result.totalFailureCount == 0 else { exit(1) }
    print("Executed 3 tests, with 0 failures")
  }
}
#endif
