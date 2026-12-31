// Messages of the headset's companion service (com.oculus.companion.server).
import { message } from './proto';

export const Method = {
  HELLO: 1,
  AUTHENTICATE: 2,
  WIFI_SCAN: 1001,
  WIFI_CONNECT: 1002,
  WIFI_STATUS: 1003,
  SET_USER_SECRET: 2003,
  SET_ACCESS_TOKENS: 2302,
  NAME_SET: 6015,
  HMD_STATUS: 8001,
  HMD_VERSION: 8002,
  TIME_SET: 9002,
  NUX_HMD_STATUS: 9203,
  NUX_SETUP: 9204,
  DEVICE_PROVISION: 26001,
  DEVICE_CERTIFICATE_INSTALLER: 26002,
  DEVICE_REGISTRATION_CHALLENGE: 26003,
} as const;
export type Method = (typeof Method)[keyof typeof Method];

/** `provision` values: 2 means that a device certificate is installed. */
export const PROVISIONED = 2;

export const NUX_COMPLETE = 8;

export const WifiAuth = { NONE: 1, EAP: 2, WPA: 3, WEP: 4, SAE: 5, OWE: 6 } as const;

export const ErrorCode = {
  UNKNOWN: 0,
  BAD_ARGUMENT: 4,
  AUTHENTICATION_FAILURE: 5,
  TIMED_OUT: 6,
  USER_PIN_REQUIRED: 8,
  WIFI_NO_NETWORK: 11,
  WIFI_INVALID_AUTH: 12,
  BAD_ACCESS_TOKEN: 13,
  WIFI_NO_INTERNET: 16,
  WIFI_AUTH_TIMEOUT: 17,
  WIFI_IP_CONFIG_FAIL: 18,
  WIFI_CAPTIVE_PORTAL: 21,
  WRONG_USER: 901,
} as const;

export interface Request {
  version: number;
  method: number;
  seq: number;
  body?: Uint8Array;
}
export const Request = message<Request>({ version: [1, 'int'], method: [2, 'int'], seq: [3, 'int'], body: [4, 'bytes'] });

export interface Response {
  seq?: number;
  code?: number; // 0 success, 1 fail, 2 fail, retry
  body?: Uint8Array;
}
export const Response = message<Response>({ seq: [1, 'int'], code: [2, 'int'], body: [3, 'bytes'] });

export interface ErrorDetails {
  code: number;
  debug?: string;
  shown?: string;
  codeV2?: number;
}
export const ErrorDetails = message<ErrorDetails>({ code: [1, 'int'], debug: [2, 'string'], shown: [3, 'string'], codeV2: [5, 'int'] });

export interface HelloRequest {
  publicKey: Uint8Array;
  challenge: Uint8Array;
  knownCertFingerprint?: Uint8Array;
  appId?: string;
  appVersion?: string;
}
export const HelloRequest = message<HelloRequest>({
  publicKey: [1, 'bytes'],
  challenge: [2, 'bytes'],
  knownCertFingerprint: [3, 'bytes'],
  appId: [4, 'string'],
  appVersion: [5, 'string'],
});

export interface HelloResponse {
  signedData: Uint8Array;
  signature: Uint8Array;
  certificate?: Uint8Array;
  provision?: number;
  registrationChallengeRequest?: string;
}
export const HelloResponse = message<HelloResponse>({
  signedData: [1, 'bytes'],
  signature: [2, 'bytes'],
  certificate: [3, 'bytes'],
  provision: [4, 'int'],
  registrationChallengeRequest: [5, 'string'],
});

export interface HelloSignedData {
  publicKey: Uint8Array;
  authChallenge?: Uint8Array; // only sent by a headset that has an owner
  locked?: boolean;
  managed?: boolean;
}
export const HelloSignedData = message<HelloSignedData>({
  publicKey: [1, 'bytes'],
  authChallenge: [2, 'bytes'],
  locked: [3, 'bool'],
  managed: [4, 'bool'],
});

export interface Bytes {
  value: Uint8Array;
}
/** AuthenticateRequest and OculusSetUserSecretRequest. */
export const Bytes = message<Bytes>({ value: [1, 'bytes'] });

export interface Text {
  value: string;
}
/** NameSetRequest, DeviceProvisionRequest and DeviceCertificateInstallerRequest. */
export const Text = message<Text>({ value: [1, 'string'] });

export interface TimeSet {
  timeMs?: number;
  timezone?: string;
}
export const TimeSet = message<TimeSet>({ timeMs: [1, 'int'], timezone: [2, 'string'] });

export interface WifiNetwork {
  ssid: string;
  auth: number[];
  signalLevel?: number;
}
export const WifiNetwork = message<WifiNetwork>({ ssid: [1, 'string'], auth: [2, 'int', 'repeated'], signalLevel: [3, 'int'] });

export interface WifiScanResponse {
  networks: WifiNetwork[];
  mac?: string;
}
export const WifiScanResponse = message<WifiScanResponse>({ networks: [1, WifiNetwork, 'repeated'], mac: [2, 'string'] });

export interface WifiConnect {
  ssid: string;
  password?: string;
  auth?: number;
  hidden?: boolean;
  username?: string;
}
export const WifiConnect = message<WifiConnect>({
  ssid: [1, 'string'],
  password: [2, 'string'],
  auth: [3, 'int'],
  hidden: [4, 'bool'],
  username: [5, 'string'],
});

export interface WifiStatus {
  enabled?: boolean;
  network?: WifiNetwork;
  reachability?: number; // 1 means that the headset reached its server
}
export const WifiStatus = message<WifiStatus>({ enabled: [1, 'bool'], network: [2, WifiNetwork], reachability: [3, 'int'] });

export interface LocaleSet {
  language: string;
  country?: string;
}
export const LocaleSet = message<LocaleSet>({ language: [1, 'string'], country: [2, 'string'] });

export interface NuxSetup {
  locale?: LocaleSet;
  wifi?: WifiConnect;
}
export const NuxSetup = message<NuxSetup>({ locale: [1, LocaleSet], wifi: [2, WifiConnect] });

export interface NuxStatus {
  status?: number;
  updatePercent?: number;
  language?: string; // locale chosen in the headset, "" if none yet
}
export const NuxStatus = message<NuxStatus>({ status: [1, 'int'], updatePercent: [4, 'int'], language: [13, 'string'] });

export interface AccessTokens {
  meta: string;
  horizon: string;
  userId?: string;
  metaUserId?: string;
}
export const AccessTokens = message<AccessTokens>({ meta: [1, 'string'], horizon: [2, 'string'], userId: [3, 'string'], metaUserId: [4, 'string'] });

export interface RegistrationChallenge {
  provision: number;
  request?: string;
}
export const RegistrationChallenge = message<RegistrationChallenge>({ provision: [1, 'int'], request: [2, 'string'] });

export interface Registration {
  pkg: string;
  signer: string;
  provision: number;
}
export const Registration = message<Registration>({ pkg: [1, 'string'], signer: [2, 'string'], provision: [3, 'int'] });

export interface CertificateInstalled {
  before: number;
  after: number;
}
export const CertificateInstalled = message<CertificateInstalled>({ before: [1, 'int'], after: [2, 'int'] });

export interface HeadsetStatus {
  battery?: number;
  charging?: boolean;
  wifiConnected?: boolean;
  serverReachable?: boolean;
  ip?: string;
  primaryConnected?: boolean;
  secondaryConnected?: boolean;
  primaryBattery?: number;
  secondaryBattery?: number;
  updateAvailable?: boolean;
  updatePercent?: number;
  signedIn?: boolean;
  signedInMeta?: boolean;
  setupDone?: boolean;
  setupStatus?: number;
}
export const HeadsetStatus = message<HeadsetStatus>({
  battery: [1, 'int'],
  charging: [4, 'bool'],
  wifiConnected: [13, 'bool'],
  serverReachable: [14, 'bool'],
  ip: [15, 'string'],
  primaryConnected: [22, 'bool'],
  secondaryConnected: [24, 'bool'],
  primaryBattery: [27, 'int'],
  secondaryBattery: [28, 'int'],
  updateAvailable: [31, 'bool'],
  updatePercent: [33, 'int'],
  signedIn: [51, 'bool'],
  signedInMeta: [52, 'bool'],
  setupDone: [72, 'bool'],
  setupStatus: [73, 'int'],
});

export interface HeadsetVersion {
  display: string;
  model?: string;
  serial?: string;
  incremental?: string;
  name?: string;
}
export const HeadsetVersion = message<HeadsetVersion>({
  display: [5, 'string'],
  model: [11, 'string'],
  serial: [13, 'string'],
  incremental: [33, 'string'],
  name: [37, 'string'],
});
