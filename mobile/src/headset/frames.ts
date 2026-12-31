// A message crosses Bluetooth in numbered pieces: two bytes with the top bit set
// on the last piece and a 15-bit counter below it, then the data.

const LAST = 0x80;

/** What a read returns while the headset has nothing to send. */
export const isIdle = (piece: Uint8Array) => piece.length < 2;

export function split(data: Uint8Array, size: number): Uint8Array[] {
  const room = size - 2;
  if (room < 1) throw new Error('pieces are too small');
  const out: Uint8Array[] = [];
  for (let at = 0, n = 0; at < data.length || n === 0; at += room, n++) {
    const part = data.subarray(at, at + room);
    const piece = new Uint8Array(part.length + 2);
    piece[0] = ((n >> 8) & 0x7f) | (at + room >= data.length ? LAST : 0);
    piece[1] = n & 0xff;
    piece.set(part, 2);
    out.push(piece);
  }
  return out;
}

export class Joiner {
  private parts: Uint8Array[] = [];

  /** Returns the whole message once its last piece is in. */
  add(piece: Uint8Array): Uint8Array | null {
    const n = ((piece[0] & 0x7f) << 8) | piece[1];
    if (n !== (this.parts.length & 0x7fff)) {
      this.parts = [];
      throw new Error('a piece of the message is missing');
    }
    this.parts.push(piece.subarray(2));
    if (!(piece[0] & LAST)) return null;
    const out = new Uint8Array(this.parts.reduce((sum, p) => sum + p.length, 0));
    let at = 0;
    for (const p of this.parts) {
      out.set(p, at);
      at += p.length;
    }
    this.parts = [];
    return out;
  }
}
