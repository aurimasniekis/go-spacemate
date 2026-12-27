/**
 * The mark of the application: a helmet and an orbit, related to the mark of
 * SpaceMan. Its colours are fixed, they do not follow the theme. It is the same
 * drawing as public/favicon.svg and docs/public/logo.svg: change all three.
 * The size is for the sign-in and setup pages, which give it none. It is
 * decoration: the heading beside it already names the application.
 */
export const Logo = () => (
  <svg width="36" height="36" viewBox="0 0 32 32" fill="none" aria-hidden="true">
    <rect width="32" height="32" rx="7" fill="#011627" />
    <path d="M2.5 19a13.5 4.5 0 0 1 27 0" stroke="#c792ea" strokeWidth="1.8" strokeLinecap="round" transform="rotate(-25 16 19)" />
    <rect x="4.5" y="10" width="4" height="8" rx="2" fill="#82aaff" />
    <rect x="23.5" y="10" width="4" height="8" rx="2" fill="#82aaff" />
    <circle cx="16" cy="14" r="10" fill="#82aaff" />
    <rect x="9" y="9.5" width="14" height="9" rx="4" fill="#011627" />
    <path d="M12 14v-.5a2 2 0 0 1 2-2h2" stroke="#82aaff" strokeWidth="2" strokeLinecap="round" />
    <path d="M2.5 19a13.5 4.5 0 0 0 27 0" stroke="#011627" strokeWidth="4" strokeLinecap="butt" transform="rotate(-25 16 19)" />
    <path d="M2.5 19a13.5 4.5 0 0 0 27 0" stroke="#c792ea" strokeWidth="1.8" strokeLinecap="round" transform="rotate(-25 16 19)" />
  </svg>
)
