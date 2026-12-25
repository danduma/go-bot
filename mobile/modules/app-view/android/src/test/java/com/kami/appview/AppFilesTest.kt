package com.kami.appview

import com.kami.appview.MessageAllowance.Answer.FLOOD
import com.kami.appview.MessageAllowance.Answer.LATER
import com.kami.appview.MessageAllowance.Answer.YES
import java.io.File
import java.nio.file.Files
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The same cases as in mobile/tests/native/AppViewTests.swift. */
class AppFilesTest {
  private val base = Files.createTempDirectory("kami-app-view").toFile()
  private val folder = File(base, "app")
  private val files: AppFiles

  init {
    File(folder, "assets").mkdirs()
    File(base, "secret.txt").writeText("secret")
    File(base, "\u0301secret.txt").writeText("secret")
    File(folder, "index.html").writeText("<!doctype html>")
    File(folder, "assets/ten.bin").writeText("0123456789")
    File(folder, "caf\u00e9 100%.txt").writeText("x")
    Files.createSymbolicLink(File(folder, "link.txt").toPath(), File(base, "secret.txt").toPath())
    Files.createSymbolicLink(File(folder, "up").toPath(), base.toPath())
    // Android's own data folder is reached through a link, which must not count against the app.
    Files.createSymbolicLink(File(base, "same").toPath(), folder.toPath())
    files = AppFiles(File(base, "same"))
  }

  @After fun clean() { base.deleteRecursively() }

  @Test fun opensTheAppsOwnFiles() {
    assertEquals("index.html", files.find("/")?.name)
    assertEquals(10L, files.find("/assets/ten.bin")?.length())
    assertNotNull(files.find("/caf%C3%A9%20100%25.txt"))
    assertEquals("text/javascript; charset=utf-8", AppFiles.type("worker.MJS"))
    assertEquals("application/wasm", AppFiles.type("app.wasm"))
    assertEquals("application/octet-stream", AppFiles.type("js"))
  }

  @Test fun nothingOutsideTheFolderOpens() {
    for (path in listOf("/../secret.txt", "/%2e%2e/secret.txt", "/..%2fsecret.txt", "/assets/../../secret.txt", "/assets/%2E%2E/%2E%2E/secret.txt",
      "/%252e%252e/secret.txt", "/..%5csecret.txt", "/link.txt", "/up/secret.txt", "/up/app/index.html", "/assets", "/assets/",
      "//secret.txt", "/./index.html", "/index.html%00.png", "/%ff", "/%2", "/%zz", "index.html", "/$folder/index.html", "$base/secret.txt",
      // An accent after an encoded slash hid it from the check in Swift.
      "/..%2F%CC%81secret.txt", "/assets%2F%CC%81ten.bin", "/assets%2F%CC%81", "/%CC%81", "/index.html%00%CC%81",
      // Longer than the file system takes, which it answers with an exception.
      "/" + "a".repeat(300), "/" + "a/".repeat(3000))) {
      assertNull(path, files.find(path))
    }
  }

  @Test fun ranges() {
    assertEquals(AppFiles.Range.Whole, AppFiles.range(null, 10))
    assertEquals(AppFiles.Range.Part(0, 1), AppFiles.range("bytes=0-1", 10))
    assertEquals(AppFiles.Range.Part(4, 9), AppFiles.range("bytes=4-", 10))
    assertEquals(AppFiles.Range.Part(7, 9), AppFiles.range("bytes=-3", 10))
    assertEquals(AppFiles.Range.Part(0, 9), AppFiles.range("bytes=-30", 10))
    assertEquals(AppFiles.Range.Part(8, 9), AppFiles.range("bytes=8-99", 10))
    assertEquals(AppFiles.Range.Impossible, AppFiles.range("bytes=10-", 10))
    assertEquals(AppFiles.Range.Impossible, AppFiles.range("bytes=0-", 0))
    assertEquals(AppFiles.Range.Part(2, 9), AppFiles.range("bytes=2-99999999999999999999", 10))
    assertEquals(AppFiles.Range.Part(0, 9), AppFiles.range("bytes=-99999999999999999999", 10))
    for (header in listOf("bytes=-0", "bytes=99999999999999999999-", "bytes=5-2", "bytes=", "bytes=-", "bytes=5", "bytes=a-b", "bytes=1-2-3", "bytes=--1", "bytes=+1-2", "bytes=\u0661-2", "bytes=1\u0301-2")) {
      assertEquals(header, AppFiles.Range.Impossible, AppFiles.range(header, 10))
    }
    // Other units and several ranges at once may be ignored, and are.
    for (header in listOf("lines=0-1", "bytes=0-1,4-5")) assertEquals(header, AppFiles.Range.Whole, AppFiles.range(header, 10))
  }

  @Test fun aStreamEndsWhereTheRangeDoes() {
    val stream = FirstBytes(File(folder, "assets/ten.bin").inputStream(), 6)
    assertEquals(6, stream.available())
    assertEquals(4L, stream.skip(4))
    assertEquals("45", stream.readBytes().decodeToString())
    assertEquals(-1, stream.read())
    assertEquals(0L, stream.skip(3))
  }

  @Test fun addresses() {
    val id = "018f6d2e-0000-7000-8000-000000000001"
    for (bad in listOf("", "a", id.uppercase(), "$id\n", "$id/", "{$id}", id.replace("-", ""), "$id@b", "$id:1",
      // iOS cannot keep data for this one.
      "00000000-0000-0000-0000-000000000000")) assertNull(bad, AppAddress.of(bad, emptyList()))
    for (outside in listOf("http://a.com", "https://a.com/", "https://a.com; script-src *", "https://*", "https:", "*", "https://a.com\n", "https://me@a.com", "file://a")) {
      assertNull(outside, AppAddress.of(id, listOf(outside)))
    }
    val address = AppAddress.of(id, listOf("https://api.example.com", "wss://a.com:8443"))!!
    assertTrue(address.policy.contains("default-src 'self' data: blob: https://api.example.com wss://a.com:8443;"))
    assertTrue(address.owns("https://app-$id.invalid/a?b#c"))
    for (url in listOf("https://app-${id.dropLast(1)}2.invalid/", "https://app-$id.invalid:1/", "https://me@app-$id.invalid/", "https://app-$id.invalid.x/", "http://app-$id.invalid/", "file:///index.html")) {
      assertFalse(url, address.owns(url))
    }
    assertTrue(address.allows("https://api.example.com/v1?q"))
    for (url in listOf("https://api.example.com.evil.test/", "https://api.example.com:444/", "https://api.example.com@evil.test/", "http://api.example.com/")) {
      assertFalse(url, address.allows(url))
    }
  }

  @Test fun aPageMaySendMuchButNotEverything() {
    var allowance = MessageAllowance(100.0)
    repeat(20_000) { assertEquals(YES, allowance.take(10, 100.0)) }
    assertEquals(LATER, allowance.take(10, 100.0))
    assertEquals(YES, allowance.take(10, 100.1))
    allowance = MessageAllowance(0.0)
    repeat(8) { assertEquals(YES, allowance.take(4 * 1024 * 1024, 0.0)) }
    assertEquals(LATER, allowance.take(1, 0.0))
    // A message that was refused costs nothing, so a smaller one still gets through.
    allowance = MessageAllowance(0.0)
    assertEquals(LATER, allowance.take(33 * 1024 * 1024, 100_000.0))
    assertEquals(YES, allowance.take(32 * 1024 * 1024, 100_000.0))
    // A steady thousand a second is allowed for as long as it lasts.
    allowance = MessageAllowance(0.0)
    for (at in 1..100_000) assertEquals(YES, allowance.take(1000, at / 1000.0))
    // Asking again with every frame is no flood either, however long it takes.
    for (frame in 1..100_000) assertTrue(allowance.take(4 * 1024 * 1024, 100 + frame / 60.0) != FLOOD)
    allowance = MessageAllowance(0.0)
    assertEquals(70_000, (0..70_000).indexOfFirst { allowance.take(1, 0.0) == FLOOD })
  }

  @Test fun headHasASizeAndNoBody() {
    assertEquals(10, NoBytes(10).available())
    assertEquals(-1, NoBytes(10).read())
  }

  @Test fun anAppThatClosedKamiIsNotOpenedByItself() {
    val marks = File(base, "open")
    val (one, two, three) = List(3) { Any() }
    var apps = OpenApps(marks, isInFront = true)
    assertTrue(apps.mayOpen("a"))
    apps.show("a", one); apps.show("a", two); apps.show("b", three)
    // Opened again in the same run, as for a new build.
    assertTrue(apps.mayOpen("a"))
    apps.show(null, two)
    apps.show("c", three)
    // Kami ends here, with "a" and "c" in front.
    apps = OpenApps(marks, isInFront = true)
    assertEquals(listOf(false, true, false), listOf("a", "b", "c").map(apps::mayOpen))
    // Not at the start after that either, until the person says so.
    apps.isInFront = false; apps.isInFront = true
    apps = OpenApps(marks, isInFront = true)
    assertFalse(apps.mayOpen("a"))
    apps.allow("a")
    assertTrue(apps.mayOpen("a"))
    apps.show("a", one)
    // Kami ending in the background is what phones do all day, and no app's fault.
    apps.isInFront = false
    assertTrue(OpenApps(marks, isInFront = true).mayOpen("a"))
    // Nor is it the fault of an app that gets a new build there.
    apps.show(null, one); apps.show("a", one)
    apps = OpenApps(marks, isInFront = false)
    assertEquals(listOf(true, false), listOf("a", "c").map(apps::mayOpen))
    apps.show("a", one)
    assertTrue(OpenApps(marks, isInFront = true).mayOpen("a"))
    apps.isInFront = true
    assertFalse(OpenApps(marks, isInFront = true).mayOpen("a"))
    // While Android ends Kami it also says that Kami leaves the front.
    apps.isEnding = true
    apps.isInFront = false
    apps.show(null, one)
    assertFalse(OpenApps(marks, isInFront = true).mayOpen("a"))
    // Hidden or paused.
    apps.isEnding = false
    apps.isInFront = true
    assertTrue(OpenApps(marks, isInFront = true).mayOpen("a"))
  }
}
