export default function NotFound() {
  return (
    <main className="page">
      <p className="brand">Zentik</p>
      <h1 className="head">Nothing is here</h1>
      <p className="sub">This address does not lead to a project you belong to. It may be mistyped, or you may be signed in as someone else.</p>
      <div className="actions">
        <a className="go" href="/">
          Go to your project
        </a>
      </div>
    </main>
  );
}
