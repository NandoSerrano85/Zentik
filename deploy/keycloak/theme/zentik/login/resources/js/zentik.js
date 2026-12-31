// What Keycloak's pages (26.8.4) leave out for somebody who does not see them
// or does not use a mouse. Without this script every page still works as
// Keycloak made it.
document.addEventListener("DOMContentLoaded", () => {
  const byId = (id) => document.getElementById(id);

  // Somebody asked for their password again, whose account has been locked
  // since, is shown a second field for the username, and both labels name it.
  const whose = byId("kc-attempted-username");
  const its = whose?.closest(".pf-v5-c-form__group")?.querySelector("label");
  if (its) its.htmlFor = whose.id;
  // On the page that sets up a second factor, the labels name a field that
  // is not there.
  for (const label of document.querySelectorAll("label[for]")) {
    if (byId(label.htmlFor)) continue;
    const field = label.closest(".pf-v5-c-form__group")?.querySelector("input:not([type=hidden])");
    if (field?.id) label.htmlFor = field.id;
  }
  // What is wrong with a field is said with the field.
  for (const field of document.querySelectorAll('input[aria-invalid="true"]')) {
    const why = field.closest(".pf-v5-c-form__group")?.querySelector('[id^="input-error-"]:not([id^="input-error-container"])');
    if (why) field.setAttribute("aria-describedby", why.id);
  }
  // Except for a new password: what Keycloak refuses it for is said above the
  // form, and what its own check finds as somebody leaves the field appears
  // under it later.
  const fresh = byId("kc-passwd-update-form") && byId("password-new");
  const under = byId("input-error-container-password-new");
  if (fresh && under) {
    const above = document.querySelector(".pf-v5-c-alert.pf-m-danger .pf-v5-c-alert__title");
    if (above) {
      above.id ||= "zk-refused";
      fresh.setAttribute("aria-invalid", "true");
    }
    fresh.setAttribute("aria-describedby", above ? `${under.id} ${above.id}` : under.id);
    new MutationObserver(() => fresh.setAttribute("aria-invalid", String(under.textContent.trim() !== ""))).observe(under, { childList: true });
  }

  // Somebody with two authenticator apps chooses one by its tile, which
  // answers only a mouse and does not show which is chosen. These are radio
  // buttons in all but name, so they are made to act as such. The choice
  // itself stays Keycloak's own click.
  const tiles = [...document.querySelectorAll('#kc-otp-login-form [id^="kc-otp-credential-"]')];
  if (tiles.length > 0) {
    const show = (chosen) => {
      for (const tile of tiles) {
        tile.setAttribute("aria-checked", String(tile === chosen));
        tile.tabIndex = tile === chosen ? 0 : -1;
      }
    };
    tiles[0].parentElement.setAttribute("role", "radiogroup");
    tiles[0].parentElement.setAttribute("aria-label", "Which device");
    const first = byId("selectedCredentialId")?.getAttribute("value");
    for (const [at, tile] of tiles.entries()) {
      tile.setAttribute("role", "radio");
      tile.addEventListener("click", () => show(tile));
      tile.addEventListener("keydown", (e) => {
        const step = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1, " ": 0, Enter: 0 }[e.key];
        if (step === undefined) return;
        e.preventDefault();
        const to = tiles[(at + step + tiles.length) % tiles.length];
        to.click();
        to.focus();
      });
    }
    show(tiles.find((tile) => first && tile.getAttribute("onclick")?.includes(first)) ?? tiles[0]);
  }

  // The page that has run out calls both its links the same.
  for (const [id, name] of [["loginRestartLink", "start again"], ["loginContinueLink", "continue"]]) {
    const link = byId(id);
    if (!link) continue;
    link.textContent = name;
    if (link.nextSibling?.nodeType === Node.TEXT_NODE) link.nextSibling.data = link.nextSibling.data.replace(/^\s+\./, ".");
  }

  // Text that is on a page when it loads is not always announced, and the
  // title is; Keycloak gives all its pages the same one, and heads the page
  // for a code as it does the one for a password.
  const head = byId("kc-otp-login-form") ? "Enter your code" : byId("kc-page-title")?.textContent.trim();
  const wrong = document.querySelector('input[aria-invalid="true"], .pf-v5-c-alert.pf-m-danger');
  const signingIn = byId("kc-form-login") || byId("kc-otp-login-form");
  // Somebody added without a name or an email is shown those fields marked as
  // wrong before they have entered anything, so nothing was refused yet.
  const refused = byId("kc-update-profile-form") ? "Not finished" : "Not accepted";
  if (head) document.title = `${wrong ? (signingIn ? "Not signed in" : `${refused}: ${head}`) : head} \u00b7 Zentik`;
});
