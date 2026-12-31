<#-- Keycloak's own page leaves this empty for a theme to fill. On its
     sign-in page the links are those of Zentik's; on any other page there is
     one, back to Zentik, which knows whether somebody is signed in. After an
     error it leads to the sign-in, which is what the errors say to do. The words are those beside Zentik's sign-in
     (web/components/Front.tsx). -->
<#macro content>
<nav class="zk-more" aria-label="Other pages">
<#if (pageId!"") == "login">
  <a href="${properties.zentikUrl}/register">Get an account</a>
  <a href="${properties.zentikUrl}/">What Zentik is</a>
<#elseif (pageId!"") == "error">
  <a href="${properties.zentikUrl}/sign-in">Back to Zentik</a>
<#else>
  <a href="${properties.zentikUrl}/">Back to Zentik</a>
</#if>
</nav>
<div class="zk-side">
  <p class="zk-side-title">One queue for a team and its agents.</p>
  <p class="zk-side-say">Agents do the routine work. Anything that changes what the team is building waits for a person, who sees the old value beside the new one.</p>
</div>
</#macro>
