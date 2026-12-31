// A pretend headset that follows the companion service of the Quest 3's system.
// The tests talk to it, and so does the app in a browser, where there is no Bluetooth.
import { hmac } from '@noble/hashes/hmac.js';
import { sha256 } from '@noble/hashes/sha2.js';
import nacl from 'tweetnacl';
import { QUEST_3 } from './discovery';
import { Joiner, split } from './frames';
import type { Pipe } from './link';
import {
  AccessTokens,
  Bytes,
  CertificateInstalled,
  ErrorCode,
  ErrorDetails,
  HeadsetStatus,
  HeadsetVersion,
  HelloRequest,
  HelloResponse,
  HelloSignedData,
  Method,
  NUX_COMPLETE,
  NuxSetup,
  NuxStatus,
  PROVISIONED,
  Registration,
  RegistrationChallenge,
  Request,
  Response,
  Text,
  TimeSet,
  WifiAuth,
  WifiConnect,
  WifiNetwork,
  WifiScanResponse,
  WifiStatus,
} from './messages';

const OPEN_METHODS: number[] = [
  Method.HMD_STATUS,
  Method.HMD_VERSION,
  Method.WIFI_STATUS,
  Method.NUX_HMD_STATUS,
  Method.DEVICE_PROVISION,
  Method.DEVICE_CERTIFICATE_INSTALLER,
  Method.DEVICE_REGISTRATION_CHALLENGE,
];

const NOT_PROVISIONED = 1;
const PROVISION_IDENTITY = 1400;
const PROVISION_CERTIFICATE = 1402;

class Refused extends Error {
  constructor(
    public code: number,
    message: string,
  ) {
    super(message);
  }
}

const b64url = (b: Uint8Array) => btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const fromB64 = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/').replace(/[\s=]/g, '')), (c) => c.charCodeAt(0));
const json64 = (o: object) => b64url(new TextEncoder().encode(JSON.stringify(o)));
const pem = (der: ArrayBuffer) => `-----BEGIN PUBLIC KEY-----\n${btoa(String.fromCharCode(...new Uint8Array(der)))}\n-----END PUBLIC KEY-----\n`;
const RSA = { name: 'RSASSA-PKCS1-v1_5', hash: 'SHA-256' };

export interface SimNetwork extends WifiNetwork {
  password?: string;
  online?: boolean;
}

export class SimHeadset {
  name = 'Quest 3';
  secret: Uint8Array | null = null;
  provision = NOT_PROVISIONED;
  certificate = '';
  tokens: AccessTokens | null = null;
  network: SimNetwork | null = null;
  timeMs = 0;
  language = '';
  /** Methods in the order in which they arrived. */
  log: number[] = [];
  /** Time that each answer takes. */
  delayMs = 0;
  /** Data bytes per piece, and what a read returns. */
  mtu = 247;
  networks: SimNetwork[] = [
    { ssid: 'Apartment 4', auth: [WifiAuth.WPA], signalLevel: 4, password: 'lighthouse', online: true },
    { ssid: 'Apartment 4 5G', auth: [WifiAuth.SAE, WifiAuth.WPA], signalLevel: 3, password: 'lighthouse', online: true },
    { ssid: 'FRITZ!Box 7590', auth: [WifiAuth.WPA], signalLevel: 2, password: 'x', online: true },
    { ssid: 'Cafe Guest', auth: [], signalLevel: 1, online: false },
  ];
  private nonce = '';
  private identity: CryptoKeyPair | null = null;

  /**
   * `trustedKey` is the server key built into the headset's system (PEM); a stock
   * headset has Meta's. `server` is where its system sends requests.
   */
  constructor(
    readonly serial: string,
    private options: { trustedKey?: () => Promise<string>; server?: string } = {},
  ) {}

  advertisement() {
    return {
      id: this.serial,
      name: this.name,
      rssi: -48,
      manufacturerData: Uint8Array.of(0x8e, 0x05, ...new TextEncoder().encode(this.serial)),
      serviceData: Uint8Array.of(QUEST_3, this.secret ? 1 : 0),
    };
  }

  connect(): Pipe & { drop(): void } {
    let end!: () => void;
    let isClosed = false;
    const closed = new Promise<void>((r) => (end = r));
    const drop = () => {
      isClosed = true;
      end();
    };
    const size = this.mtu - 5;
    const joiner = new Joiner();
    const outbox: Uint8Array[] = [];
    const session = new Session(this, (data) => outbox.push(...split(data, size)));
    return {
      size,
      closed,
      drop,
      close: async () => drop(),
      write: async (piece) => {
        if (isClosed) throw new Error('not connected');
        if (piece.length > size) throw new Error('write is too long');
        const whole = joiner.add(piece);
        if (whole) setTimeout(() => void session.handle(whole), this.delayMs);
      },
      read: async () => {
        if (isClosed) throw new Error('not connected');
        return outbox.shift() ?? Uint8Array.of(0xff);
      },
    };
  }

  private async join(w: WifiConnect) {
    const n = this.networks.find((x) => x.ssid === w.ssid);
    if (!n) throw new Refused(ErrorCode.WIFI_NO_NETWORK, 'no such network');
    if ((n.password ?? '') !== (w.password ?? '')) throw new Refused(ErrorCode.WIFI_INVALID_AUTH, 'wrong password');
    this.network = n;
    if (!n.online) throw new Refused(ErrorCode.WIFI_NO_INTERNET, 'server unreachable');
  }

  private async serverClaims(jwt: string): Promise<any> {
    const [head, claims, signature] = jwt.split('.');
    const text = await this.options.trustedKey?.();
    if (!text) throw new Refused(PROVISION_IDENTITY, 'signature verification failed');
    const der = fromB64(text.replace(/-----[^-]+-----/g, ''));
    const key = await crypto.subtle.importKey('spki', der, RSA, false, ['verify']);
    const ok = await crypto.subtle.verify(RSA, key, fromB64(signature), new TextEncoder().encode(`${head}.${claims}`));
    if (!ok) throw new Refused(PROVISION_IDENTITY, 'signature verification failed');
    return JSON.parse(new TextDecoder().decode(fromB64(claims)));
  }

  async answer(method: number, body: Uint8Array): Promise<Uint8Array | void> {
    switch (method) {
      case Method.HMD_STATUS:
        return HeadsetStatus.encode({
          battery: 82,
          charging: false,
          wifiConnected: !!this.network,
          serverReachable: !!this.network?.online,
          ip: this.network ? '192.168.1.73' : undefined,
          primaryConnected: true,
          secondaryConnected: true,
          primaryBattery: 90,
          secondaryBattery: 70,
          updateAvailable: false,
          signedIn: !!this.tokens,
          signedInMeta: !!this.tokens,
          setupDone: !!this.tokens,
          setupStatus: this.tokens ? NUX_COMPLETE : 0,
        });
      case Method.HMD_VERSION:
        return HeadsetVersion.encode({ display: '205.0.0', model: 'Quest 3', serial: this.serial, incremental: '53145330037100520', name: this.name });
      case Method.NUX_HMD_STATUS:
        return NuxStatus.encode({ status: this.tokens ? NUX_COMPLETE : 0, language: this.language });
      case Method.WIFI_SCAN:
        return WifiScanResponse.encode({ networks: this.networks });
      case Method.WIFI_STATUS:
        return WifiStatus.encode({ enabled: true, network: this.network ?? undefined, reachability: this.network?.online ? 1 : 2 });
      case Method.WIFI_CONNECT:
        return this.join(WifiConnect.decode(body));
      case Method.NUX_SETUP: {
        const s = NuxSetup.decode(body);
        if (s.locale) this.language = s.locale.language;
        return s.wifi && this.join(s.wifi);
      }
      case Method.TIME_SET:
        this.timeMs = TimeSet.decode(body).timeMs ?? 0;
        return;
      case Method.NAME_SET:
        this.name = Text.decode(body).value;
        return;
      case Method.SET_ACCESS_TOKENS: {
        const t = AccessTokens.decode(body);
        if (!this.network?.online) throw new Refused(ErrorCode.UNKNOWN, 'no network');
        if (this.options.server) {
          for (const token of [t.meta, t.horizon]) {
            const r = await fetch(`${this.options.server}/api/v1/me`, { headers: { Authorization: `Bearer ${token}` } });
            if (!r.ok) throw new Refused(ErrorCode.BAD_ACCESS_TOKEN, 'token refused');
          }
        }
        this.tokens = t;
        return;
      }
      case Method.DEVICE_REGISTRATION_CHALLENGE: {
        this.nonce = b64url(nacl.randomBytes(24));
        const claims = { serial: this.serial, product: 'eureka', registration_nonce: this.nonce };
        return RegistrationChallenge.encode({ provision: this.provision, request: `${json64({ alg: 'none' })}.${json64(claims)}.` });
      }
      case Method.DEVICE_PROVISION: {
        const c = await this.serverClaims(Text.decode(body).value);
        if (c.serial !== this.serial || c.registration_nonce !== this.nonce) throw new Refused(PROVISION_IDENTITY, 'wrong nonce');
        this.identity = await crypto.subtle.generateKey(
          { ...RSA, modulusLength: 2048, publicExponent: Uint8Array.of(1, 0, 1) },
          true,
          ['sign', 'verify'],
        );
        const signature = await crypto.subtle.sign(RSA, this.identity.privateKey, new TextEncoder().encode(c.registration_challenge));
        const publicKey = pem(await crypto.subtle.exportKey('spki', this.identity.publicKey));
        const claims = {
          serial: this.serial,
          product: 'eureka',
          challenge: c.registration_challenge,
          challenge_sig: b64url(new Uint8Array(signature)),
          sig_algorithm: 'RS256',
          device_identity_pubkey: publicKey,
          pairing_identity_pubkey: publicKey,
          bcc_chain: 'simulated',
          cbor_receipt: 'simulated',
          cbor_receipt_sig: 'simulated',
        };
        return Registration.encode({
          pkg: `${json64({ alg: 'none' })}.${json64(claims)}.`,
          signer: json64({ signer_type: 'DI3' }),
          provision: this.provision,
        });
      }
      case Method.DEVICE_CERTIFICATE_INSTALLER: {
        const c = await this.serverClaims(Text.decode(body).value);
        if (c.serial !== this.serial || !this.identity) throw new Refused(PROVISION_CERTIFICATE, 'not for this headset');
        if (c.pairing_identity_cert) throw new Refused(PROVISION_CERTIFICATE, 'the test must not replace the pairing certificate');
        const before = this.provision;
        this.certificate = c.device_identity_cert;
        this.provision = PROVISIONED;
        return CertificateInstalled.encode({ before, after: this.provision });
      }
      default:
        throw new Refused(2, 'unsupported method');
    }
  }
}

class Session {
  private key: Uint8Array | null = null;
  private challenge: Uint8Array = new Uint8Array();
  private trusted = false;
  private seq = 0;

  constructor(
    private hmd: SimHeadset,
    private send: (data: Uint8Array) => void,
  ) {}

  async handle(data: Uint8Array) {
    if (!this.key) return this.hello(data);
    const n = nacl.box.nonceLength;
    const plain = nacl.box.open.after(data.subarray(n), data.subarray(0, n), this.key);
    if (!plain) return;
    const r = Request.decode(plain);
    this.hmd.log.push(r.method);
    let reply: Response;
    try {
      if (r.seq <= this.seq) throw new Refused(1, 'sequence number was used before');
      this.seq = r.seq;
      reply = { seq: r.seq, code: 0, body: (await this.run(r.method, r.body ?? new Uint8Array())) || undefined };
    } catch (e) {
      const code = e instanceof Refused ? e.code : 9;
      reply = { seq: r.seq, code: 1, body: ErrorDetails.encode({ code, debug: (e as Error).message }) };
    }
    const nonce = nacl.randomBytes(n);
    this.send(Uint8Array.of(...nonce, ...nacl.box.after(Response.encode(reply), nonce, this.key)));
  }

  private async run(method: number, body: Uint8Array) {
    if (method === Method.SET_USER_SECRET) {
      if (this.hmd.secret) throw new Refused(ErrorCode.AUTHENTICATION_FAILURE, 'already claimed');
      this.hmd.secret = Bytes.decode(body).value;
      this.trusted = true;
      return;
    }
    if (method === Method.AUTHENTICATE) {
      const right = this.hmd.secret && hmac(sha256, this.hmd.secret, this.challenge);
      if (!right || !nacl.verify(right, Bytes.decode(body).value)) throw new Refused(ErrorCode.AUTHENTICATION_FAILURE, 'wrong answer');
      this.trusted = true;
      return;
    }
    if (!this.trusted && !OPEN_METHODS.includes(method)) throw new Refused(ErrorCode.AUTHENTICATION_FAILURE, 'not authenticated');
    return this.hmd.answer(method, body);
  }

  private hello(data: Uint8Array) {
    const r = Request.decode(data);
    const h = HelloRequest.decode(r.body!);
    if (r.method !== Method.HELLO || h.publicKey.length !== 32 || h.challenge.length !== 16) return;
    const pair = nacl.box.keyPair();
    this.challenge = nacl.randomBytes(32);
    const signedData = HelloSignedData.encode({ publicKey: pair.publicKey, authChallenge: this.hmd.secret ? this.challenge : undefined });
    const body = HelloResponse.encode({ signedData, signature: new Uint8Array(256), provision: this.hmd.provision });
    this.send(Response.encode({ seq: r.seq, code: 0, body }));
    this.key = nacl.box.before(h.publicKey, pair.secretKey);
  }
}
