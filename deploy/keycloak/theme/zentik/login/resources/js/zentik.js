// Three things Keycloak's pages leave out for somebody who does not see
// them. Without this script every page still works.
document.addEventListener("DOMContentLoaded", () => {
  // On the page that sets up a second factor (26.8.4), the labels name a
  // field that is not there.
  for (const label of document.querySelectorAll("label[for]")) {
    if (document.getElementById(label.htmlFor)) continue;
    const field = label.closest(".pf-v5-c-form__group")?.querySelector("input:not([type=hidden])");
    if (field?.id) label.htmlFor = field.id;
  }
  // What is wrong with a field is said with the field.
  for (const field of document.querySelectorAll('input[aria-invalid="true"]')) {
    const why = field.closest(".pf-v5-c-form__group")?.querySelector('[id^="input-error-"]:not([id^="input-error-container"])');
    if (why) field.setAttribute("aria-describedby", why.id);
  }
  // Text that is on a page when it loads is not always announced, and the
  // title is; Keycloak gives all its pages the same one.
  const head = document.getElementById("kc-page-title")?.textContent.trim();
  const wrong = document.querySelector('input[aria-invalid="true"], .pf-v5-c-alert.pf-m-danger, #kc-error-message');
  if (head) document.title = `${wrong ? "Not signed in" : head} \u00b7 Zentik`;
});
