import { hmac } from '@noble/hashes/hmac.js';
import { sha256 } from '@noble/hashes/sha2.js';
import type { Server } from '../server';
import { HeadsetError, Link, type LinkOptions, type Pipe } from './link';
import {
  AccessTokens,
  Bytes,
  CertificateInstalled,
  ErrorCode,
  HeadsetStatus,
  HeadsetVersion,
  Method,
  NuxSetup,
  NuxStatus,
  PROVISIONED,
  Registration,
  RegistrationChallenge,
  Text,
  TimeSet,
  WifiAuth,
  WifiConnect,
  WifiNetwork,
  WifiScanResponse,
  WifiStatus,
} from './messages';

/** Reads hex the way the headset does, so that both sides get the same key from any text. */
export function secretBytes(text: string): Uint8Array {
  const digit = (c: string) => {
    const n = parseInt(c, 16);
    return Number.isNaN(n) ? -1 : n;
  };
  const out = new Uint8Array(text.length >> 1);
  for (let i = 0; i < out.length; i++) out[i] = (digit(text[i * 2]) << 4) | digit(text[i * 2 + 1]);
  return out;
}

export class NotYoursError extends Error {
  constructor() {
    super('This headset belongs to another account.');
  }
}

/** Which of a network's security types to ask for. */
export function pickAuth(offered: number[]): number {
  for (const a of [WifiAuth.WPA, WifiAuth.SAE, WifiAuth.EAP, WifiAuth.OWE, WifiAuth.WEP]) if (offered.includes(a)) return a;
  return WifiAuth.NONE;
}

export const needsPassword = (auth: number) => auth !== WifiAuth.NONE && auth !== WifiAuth.OWE;

export class Headset {
  /** The headset has an owner. */
  claimed: boolean;
  provisioned: boolean;

  private constructor(private link: Link) {
    this.claimed = !!link.signed.authChallenge;
    this.provisioned = link.hello.provision === PROVISIONED;
  }

  static async connect(pipe: Pipe, options?: LinkOptions) {
    return new Headset(await Link.open(pipe, options));
  }

  get open() {
    return this.link.open;
  }

  get closed() {
    return this.link.closed;
  }

  /** Waiting for its unlock pattern after a restart; most requests fail until then. */
  get locked() {
    return !!this.link.signed.locked;
  }

  close() {
    return this.link.close();
  }

  /** Makes the account the owner of a new headset, or proves that it is the owner. */
  async unlock(secret: string) {
    const key = secretBytes(secret);
    if (!this.claimed) {
      await this.link.request(Method.SET_USER_SECRET, Bytes.encode({ value: key }));
      this.claimed = true;
      return;
    }
    const challenge = this.link.signed.authChallenge;
    if (!challenge) return; // claimed over this very connection
    try {
      await this.link.request(Method.AUTHENTICATE, Bytes.encode({ value: hmac(sha256, key, challenge) }));
    } catch (e) {
      if (e instanceof HeadsetError && e.code === ErrorCode.AUTHENTICATION_FAILURE) throw new NotYoursError();
      throw e;
    }
  }

  async status(): Promise<HeadsetStatus> {
    return HeadsetStatus.decode(await this.link.request(Method.HMD_STATUS));
  }

  async version(): Promise<HeadsetVersion> {
    return HeadsetVersion.decode(await this.link.request(Method.HMD_VERSION));
  }

  /** Certificates are only valid with a correct clock, and a new headset may not have one. */
  async setTime(now = Date.now(), timezone = Intl.DateTimeFormat().resolvedOptions().timeZone) {
    await this.link.request(Method.TIME_SET, TimeSet.encode({ timeMs: now, timezone: timezone || undefined }));
  }

  async rename(name: string) {
    await this.link.request(Method.NAME_SET, Text.encode({ value: name }));
  }

  async scanWifi(): Promise<WifiNetwork[]> {
    const { networks } = WifiScanResponse.decode(await this.link.request(Method.WIFI_SCAN, undefined, 45_000));
    return networks.filter((n) => n.ssid);
  }

  async wifi(): Promise<WifiStatus> {
    return WifiStatus.decode(await this.link.request(Method.WIFI_STATUS));
  }

  /**
   * Joins a network. During the first setup it also takes over the phone's
   * language unless one was chosen in the headset. Returns false if the headset
   * joined but doesn't reach its server.
   */
  async joinWifi(wifi: WifiConnect, locale?: { language: string; country?: string }): Promise<boolean> {
    try {
      if (locale) {
        const nux = NuxStatus.decode(await this.link.request(Method.NUX_HMD_STATUS));
        const setup = { wifi, locale: nux.language ? undefined : locale };
        await this.link.request(Method.NUX_SETUP, NuxSetup.encode(setup), 90_000);
      } else {
        await this.link.request(Method.WIFI_CONNECT, WifiConnect.encode(wifi), 90_000);
      }
      return true;
    } catch (e) {
      if (e instanceof HeadsetError && e.code === ErrorCode.WIFI_NO_INTERNET) return false;
      throw e;
    }
  }

  /** Carries the certificate exchange between headset and server; the headset can be offline. */
  async provision(server: Server) {
    const challenge = RegistrationChallenge.decode(await this.link.request(Method.DEVICE_REGISTRATION_CHALLENGE, undefined, 30_000));
    if (challenge.provision === PROVISIONED) {
      this.provisioned = true;
      return;
    }
    if (!challenge.request) throw new HeadsetError(ErrorCode.UNKNOWN, 'no registration request');
    const signed = await server.registrationChallenge(challenge.request);
    const reg = Registration.decode(await this.link.request(Method.DEVICE_PROVISION, Text.encode({ value: signed }), 60_000));
    const pkg = await server.register(reg.pkg, drkCertificate(reg.signer));
    if ('pairing_identity_cert' in jwtClaims(pkg)) throw new Error('The server tried to replace the certificate of the controllers. Update the server first.');
    const done = CertificateInstalled.decode(
      await this.link.request(Method.DEVICE_CERTIFICATE_INSTALLER, Text.encode({ value: pkg }), 60_000),
    );
    this.provisioned = done.after === PROVISIONED;
    if (!this.provisioned) throw new HeadsetError(ErrorCode.UNKNOWN, 'the certificate was not installed');
  }

  /** The headset checks the sessions with the server before it answers, so it needs Wi-Fi. */
  async signIn(server: Server) {
    const t = await server.headsetTokens();
    await this.link.request(
      Method.SET_ACCESS_TOKENS,
      AccessTokens.encode({ meta: t.meta_access_token, horizon: t.horizon_access_token, userId: t.user_id, metaUserId: t.user_id }),
      120_000,
    );
  }
}

function base64UrlJson(s: string): Record<string, unknown> {
  const std = s.replace(/-/g, '+').replace(/_/g, '/').replace(/[\s=]/g, '');
  const bytes = Uint8Array.from(atob(std), (c) => c.charCodeAt(0));
  return JSON.parse(new TextDecoder().decode(bytes));
}

const jwtClaims = (jwt: string) => base64UrlJson(jwt.split('.')[1] ?? '');

/** The headset names the factory key that signed its package; other kinds have no certificate to pass on. */
function drkCertificate(signer: string): string | undefined {
  if (!signer) return undefined;
  const s = base64UrlJson(signer);
  return s.signer_type === 'DRK' && typeof s.signer === 'string' ? s.signer.replace(/\s/g, '') : undefined;
}
