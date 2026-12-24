/** Fills in the sign-in screen. Fixtures accept any password. */
async function signIn(page, name = 'desktop-fixture') {
  await page.locator('input[autocomplete=username]').fill(name)
  await page.locator('input[autocomplete=current-password]').fill('fixture-password')
  await page.locator('button.account-submit').click()
}
module.exports = { signIn }
