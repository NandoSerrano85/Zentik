import { AboutZentik, Front } from "@/components/Front";

// Nobody can register here, and this page takes nothing in: no form, no
// address, nothing stored. People are added by hand for now. When sign-up
// opens it goes through a paid subscription, and that is built then, not
// sketched here.
export const metadata = { title: "Get an account · Zentik" };

export default function Register() {
  return (
    <Front side={<AboutZentik />}>
      <h1 className="head">Accounts are opened by hand for now</h1>
      <p className="sub">
        Zentik is not open for sign-up yet. Each person is added by the people who run it, so there is nothing to fill in here.
      </p>
      <p className="sub">Sign-up will open later, with a paid subscription.</p>
      <p className="sub">If an account has already been opened for you, sign in.</p>
      <div className="actions">
        <a className="go" href="/sign-in">
          Sign in
        </a>
        <a className="lnk" href="/">
          What Zentik is
        </a>
      </div>
    </Front>
  );
}
