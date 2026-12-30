import { NotYoursError } from './headset/headset';
import { HeadsetError, LinkError } from './headset/link';
import { ErrorCode } from './headset/messages';
import { ServerError } from './server';

const HEADSET: Record<number, string> = {
  [ErrorCode.AUTHENTICATION_FAILURE]: 'The headset didn’t accept this phone. Connect again.',
  [ErrorCode.TIMED_OUT]: 'The headset took too long. Try again.',
  [ErrorCode.USER_PIN_REQUIRED]: 'Put the headset on and enter its unlock pattern, then try again.',
  [ErrorCode.WIFI_NO_NETWORK]: 'The headset can’t find this network. Bring it closer to the router.',
  [ErrorCode.WIFI_INVALID_AUTH]: 'The password is wrong.',
  [ErrorCode.WIFI_AUTH_TIMEOUT]: 'The network didn’t answer. Check the password and try again.',
  [ErrorCode.WIFI_IP_CONFIG_FAIL]: 'The network gave the headset no address. Restart the router or pick another network.',
  [ErrorCode.WIFI_CAPTIVE_PORTAL]: 'This network has a sign-in page. Open it in the headset, or pick another network.',
  [ErrorCode.BAD_ACCESS_TOKEN]: 'The headset’s sign-in was refused. Its system probably asks Meta’s servers instead of yours.',
  [ErrorCode.WRONG_USER]: 'Another account is signed in on the headset.',
  1400: 'The headset doesn’t trust your server’s signature. That needs a system built for your server; a stock one only trusts Meta.',
  1402: 'The headset couldn’t install the certificate.',
};

export function explain(e: unknown): string {
  if (e instanceof NotYoursError) return 'This headset belongs to another account. Sign in with that account, or factory-reset the headset.';
  if (e instanceof HeadsetError) return HEADSET[e.code] ?? `The headset reported a problem (${e.code}${e.details ? `: ${e.details}` : ''}).`;
  if (e instanceof LinkError) return e.reason === 'timeout' ? 'The headset isn’t answering. Keep it awake and close by.' : 'The connection to the headset was lost.';
  if (e instanceof ServerError) return e.status === 401 && e.message === 'authentication required' ? 'Your sign-in has expired. Sign out and in again.' : sentence(e.message);
  return e instanceof Error && e.message ? sentence(e.message) : 'Something went wrong.';
}

const sentence = (s: string) => s[0].toUpperCase() + s.slice(1) + (/[.!?…]$/.test(s) ? '' : '.');
