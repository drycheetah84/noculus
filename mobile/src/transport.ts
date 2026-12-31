import { PermissionsAndroid, Platform } from 'react-native';
import { BleManager, ConnectionPriority, State, type Device } from 'react-native-ble-plx';
import { CHARACTERISTIC, SERVICE, parseAdvertisement, type Found } from './headset/discovery';
import type { Pipe } from './headset/link';

export type ScanProblem = 'off' | 'denied' | 'unsupported' | 'failed';

let made: BleManager | null = null;
const ble = () => (made ??= new BleManager());

const toBytes = (s: string | null | undefined) => (s ? Uint8Array.from(atob(s), (c) => c.charCodeAt(0)) : null);
const toBase64 = (b: Uint8Array) => {
  let s = '';
  for (const c of b) s += String.fromCharCode(c);
  return btoa(s);
};

async function allowed(): Promise<boolean> {
  if (Platform.OS !== 'android') return true;
  const p = PermissionsAndroid.PERMISSIONS;
  // Before Android 12 a Bluetooth scan counted as a use of the location.
  const wanted = Number(Platform.Version) >= 31 ? [p.BLUETOOTH_SCAN, p.BLUETOOTH_CONNECT] : [p.ACCESS_FINE_LOCATION];
  const got = await PermissionsAndroid.requestMultiple(wanted);
  return wanted.every((w) => got[w] === PermissionsAndroid.RESULTS.GRANTED);
}

/** Reports headsets nearby until the returned function is called. A null problem means that all is well again. */
export function scan(onFound: (f: Found) => void, onProblem: (p: ScanProblem | null) => void): () => void {
  let stopped = false;
  let stateChange: { remove(): void } | null = null;
  // The serial number and the flags can arrive in different packets.
  const parts = new Map<string, { m: string | null; s: string | null; name: string | null }>();

  const listen = () =>
    void ble()
      .startDeviceScan([SERVICE], { allowDuplicates: true }, (error, d) => {
        if (stopped) return;
        if (error) return onProblem('failed');
        if (!d) return;
        const old = parts.get(d.id);
        const now = {
          m: d.manufacturerData ?? old?.m ?? null,
          s: Object.entries(d.serviceData ?? {}).find(([uuid]) => uuid.toLowerCase() === SERVICE)?.[1] ?? old?.s ?? null,
          name: d.localName ?? d.name ?? old?.name ?? null,
        };
        parts.set(d.id, now);
        const found = parseAdvertisement({
          id: d.id,
          name: now.name,
          rssi: d.rssi,
          manufacturerData: toBytes(now.m),
          serviceData: toBytes(now.s),
        });
        if (found) onFound(found);
      })
      .catch(() => !stopped && onProblem('failed'));

  void allowed()
    .then((ok) => {
      if (stopped) return;
      if (!ok) return onProblem('denied');
      stateChange = ble().onStateChange((s) => {
        if (stopped) return;
        if (s === State.PoweredOn) {
          onProblem(null);
          listen();
        } else if (s === State.PoweredOff) onProblem('off');
        else if (s === State.Unauthorized) onProblem('denied');
        else if (s === State.Unsupported) onProblem('unsupported');
      }, true);
    })
    .catch(() => !stopped && onProblem('failed'));

  return () => {
    stopped = true;
    stateChange?.remove();
    if (made) void made.stopDeviceScan().catch(() => {});
  };
}

export async function connect(found: Found): Promise<Pipe> {
  const manager = ble();
  await manager.stopDeviceScan().catch(() => {});
  let device: Device = await manager.connectToDevice(found.id, { timeout: 15_000, ...(Platform.OS === 'android' ? { requestMTU: 512 } : {}) });
  try {
    const closed = new Promise<void>((resolve) => {
      const s = manager.onDeviceDisconnected(found.id, () => {
        s.remove();
        resolve();
      });
    });
    device = await device.discoverAllServicesAndCharacteristics();
    if (Platform.OS === 'android') await device.requestConnectionPriority(ConnectionPriority.High).catch(() => {});
    return {
      // Five bytes less than the MTU is what the headset itself uses.
      size: Math.min(512, Math.max(18, device.mtu - 5)),
      closed,
      write: async (piece) => {
        await device.writeCharacteristicWithResponseForService(SERVICE, CHARACTERISTIC, toBase64(piece));
      },
      read: async () => toBytes((await device.readCharacteristicForService(SERVICE, CHARACTERISTIC)).value) ?? new Uint8Array(),
      close: async () => {
        await manager.cancelDeviceConnection(found.id);
      },
    };
  } catch (e) {
    await manager.cancelDeviceConnection(found.id).catch(() => {});
    throw e;
  }
}
