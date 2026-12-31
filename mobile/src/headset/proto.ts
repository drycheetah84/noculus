// The small part of protocol buffers that the headset's messages need.

type Scalar = 'int' | 'bool' | 'float' | 'string' | 'bytes';
type Field = [tag: number, type: Scalar | Codec<any>, repeated?: 'repeated'];

export interface Codec<T> {
  encode(value: T): Uint8Array;
  decode(bytes: Uint8Array): T;
}

const VARINT = 0;
const FIXED64 = 1;
const LENGTH = 2;
const FIXED32 = 5;

const wireOf = (t: Field[1]) => (t === 'int' || t === 'bool' ? VARINT : t === 'float' ? FIXED32 : LENGTH);

function putVarint(out: number[], n: bigint) {
  let v = BigInt.asUintN(64, n);
  while (v > 127n) {
    out.push(Number(v & 127n) | 128);
    v >>= 7n;
  }
  out.push(Number(v));
}

class Reader {
  at = 0;
  constructor(private b: Uint8Array) {}
  get done() {
    return this.at >= this.b.length;
  }
  varint(): bigint {
    let v = 0n;
    for (let shift = 0n; shift < 70n; shift += 7n) {
      const c = this.b[this.at++];
      if (c === undefined) break;
      v |= BigInt(c & 127) << shift;
      if (c < 128) return v;
    }
    throw new Error('truncated message');
  }
  take(n: number): Uint8Array {
    if (n > this.b.length - this.at) throw new Error('truncated message');
    this.at += n;
    return this.b.slice(this.at - n, this.at);
  }
}

function putValue(out: number[], type: Field[1], v: any) {
  if (type === 'int') putVarint(out, BigInt(v));
  else if (type === 'bool') out.push(v ? 1 : 0);
  else if (type === 'float') out.push(...new Uint8Array(new Float32Array([v]).buffer));
  else {
    const b = type === 'string' ? new TextEncoder().encode(v) : type === 'bytes' ? (v as Uint8Array) : type.encode(v);
    putVarint(out, BigInt(b.length));
    for (const c of b) out.push(c);
  }
}

function readValue(r: Reader, type: Field[1]): any {
  if (type === 'int') return Number(BigInt.asIntN(64, r.varint()));
  if (type === 'bool') return r.varint() !== 0n;
  if (type === 'float') {
    const b = r.take(4);
    return new DataView(b.buffer, b.byteOffset, 4).getFloat32(0, true);
  }
  const b = r.take(Number(r.varint()));
  return type === 'string' ? new TextDecoder().decode(b) : type === 'bytes' ? b : type.decode(b);
}

export function message<T extends object>(fields: { [K in keyof Required<T>]: Field }): Codec<T> {
  const byTag = new Map<number, [string, Field]>();
  for (const [name, f] of Object.entries(fields) as [string, Field][]) byTag.set(f[0], [name, f]);
  return {
    encode(value) {
      const out: number[] = [];
      for (const [name, [tag, type, repeated]] of Object.entries(fields) as [string, Field][]) {
        const v = (value as any)[name];
        if (v === undefined) continue;
        for (const one of repeated ? v : [v]) {
          putVarint(out, BigInt((tag << 3) | wireOf(type)));
          putValue(out, type, one);
        }
      }
      return Uint8Array.from(out);
    },
    decode(bytes) {
      const r = new Reader(bytes);
      const out: any = {};
      for (const [name, f] of byTag.values()) if (f[2]) out[name] = [];
      while (!r.done) {
        const key = Number(r.varint());
        const wire = key & 7;
        const known = byTag.get(key >>> 3);
        if (known) {
          const [name, [, type, repeated]] = known;
          if (repeated && wire === LENGTH && wireOf(type) === VARINT) {
            const packed = new Reader(r.take(Number(r.varint())));
            while (!packed.done) out[name].push(readValue(packed, type));
            continue;
          }
          if (wire === wireOf(type)) {
            const v = readValue(r, type);
            if (repeated) out[name].push(v);
            else out[name] = v;
            continue;
          }
        }
        // A field this app doesn't know.
        if (wire === VARINT) r.varint();
        else if (wire === FIXED64) r.take(8);
        else if (wire === LENGTH) r.take(Number(r.varint()));
        else if (wire === FIXED32) r.take(4);
        else throw new Error('malformed message');
      }
      return out as T;
    },
  };
}
