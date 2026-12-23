import type { NavigateFunction } from "react-router-dom";

// Only an opaque server-owned transaction can resume OIDC after any login method.
export function isOIDCResumeDestination(value: string | null): boolean {
  return value !== null && /^\/oidc\/resume\?id=[A-Za-z0-9_-]{43}$/.test(value);
}

export function navigateLoginDestination(destination: string, navigate: NavigateFunction) {
  if (isOIDCResumeDestination(destination)) {
    window.location.assign(destination);
    return;
  }
  navigate(destination, { replace: true });
}
