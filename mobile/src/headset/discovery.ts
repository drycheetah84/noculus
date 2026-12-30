import { sha256 } from '@noble/hashes/sha2.js';

export const SERVICE = '0000feb8-0000-1000-8000-00805f9b34fb';
export const CHARACTERISTIC = '7a442881-509c-47fa-ac02-b06a37d9eb76';
const MANUFACTURER = 1422;

/** `serviceData[0]` of a Quest 3. Other models may differ in ways this app doesn't know. */
export const QUEST_3 = 34;

export interface Found {
  /** Bluetooth address, or a made-up id on iOS. */
  id: string;
  name: string;
  serial: string;
  model: number;
  /** Somebody's account already owns it. */
  claimed: boolean;
  managed: boolean;
  /** Five digits that the headset shows during its first setup. */
  code: string;
  rssi: number;
}

export function pairingCode(serial: string): string {
  const d = sha256(new TextEncoder().encode(serial));
  const n = (d[0] | (d[1] << 8) | (d[2] << 16) | (d[3] << 24)) >>> 0;
  return String(n % 100_000).padStart(5, '0');
}

/** Reads an advertisement; null if it isn't a (complete) one of a headset. */
export function parseAdvertisement(a: {
  id: string;
  name?: string | null;
  rssi?: number | null;
  manufacturerData?: Uint8Array | null; // starts with the company id
  serviceData?: Uint8Array | null; // of SERVICE
}): Found | null {
  const m = a.manufacturerData;
  if (!m || m.length < 3 || (m[0] | (m[1] << 8)) !== MANUFACTURER) return null;
  const serial = new TextDecoder().decode(m.subarray(2)).replace(/\0+$/, '');
  if (!/^[0-9A-Za-z]+$/.test(serial)) return null;
  const [model = 0, flags = 0] = a.serviceData ?? [];
  return {
    id: a.id,
    name: a.name || 'Headset',
    serial,
    model,
    claimed: (flags & 1) !== 0,
    managed: (flags & 4) !== 0,
    code: pairingCode(serial),
    rssi: a.rssi ?? -100,
  };
}
