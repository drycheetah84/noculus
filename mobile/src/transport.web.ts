// A browser gets pretend headsets, to try the app without one.
import { parseAdvertisement, type Found } from './headset/discovery';
import { SimHeadset } from './headset/sim';

export type ScanProblem = 'off' | 'denied' | 'unsupported' | 'failed';

const server = location.origin;
const trustedKey = async () => (await fetch('/pki/server-signing.pub.pem')).text();
const headsets = [
  new SimHeadset('SIMULATED00001', { server, trustedKey }),
  new SimHeadset('SIMULATED00002', { server }), // a stock one, which doesn't trust the server
  new SimHeadset('SIMULATED00003', { server, trustedKey }),
];
headsets[1].name = 'Quest 3 (stock)';
headsets[2].name = 'Quest 3 (someone else’s)';
headsets[2].secret = new Uint8Array(32);
for (const h of headsets) h.delayMs = 300;

export function scan(onFound: (f: Found) => void, _: (p: ScanProblem | null) => void): () => void {
  const timers = headsets.map((h, i) =>
    setTimeout(() => {
      const f = parseAdvertisement(h.advertisement());
      if (f) onFound(f);
    }, 500 + i * 300),
  );
  return () => timers.forEach(clearTimeout);
}

export async function connect(found: Found) {
  return headsets.find((h) => h.serial === found.serial)!.connect();
}
