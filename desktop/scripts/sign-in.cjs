/** Fills in the sign-in screen. Fixtures accept any password. */
async function signIn(page, name = 'desktop-fixture') {
  await page.locator('input[autocomplete=username]').fill(name)
  await page.locator('input[autocomplete=current-password]').fill('fixture-password')
  await page.locator('button.account-submit').click()
}
/** Opens the settings from the account menu, then a group by its icon and a page by its name. Icons are the same in every language. */
async function openSettings(page, icon, name) {
  await page.locator('#account-menu-toggle').click()
  await page.locator('.account-popover button:has(.lucide-settings-2)').click()
  if (icon) await page.locator('.settings-nav button:has(.lucide-' + icon + ')').click()
  if (name) await page.locator('.settings-pages').getByRole('button', { name, exact: true }).click()
}
module.exports = { signIn, openSettings }
