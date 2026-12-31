import nacl from 'tweetnacl';
import { Joiner, isIdle, split } from './frames';
import { ErrorDetails, HelloRequest, HelloResponse, HelloSignedData, Method, Request, Response } from './messages';

/** The Bluetooth characteristic that carries requests and replies. */
export interface Pipe {
  /** Most bytes that fit in one write. */
  readonly size: number;
  write(piece: Uint8Array): Promise<void>;
  read(): Promise<Uint8Array>;
  close(): Promise<void>;
  /** Resolves when the connection is gone, whoever ended it. */
  readonly closed: Promise<void>;
}

export class LinkError extends Error {
  constructor(
    public reason: 'closed' | 'timeout' | 'garbled',
    message: string,
  ) {
    super(message);
  }
}

/** The headset understood the request and refused it. */
export class HeadsetError extends Error {
  constructor(
    public code: number,
    public details: string,
  ) {
    super(`The headset answered with error ${code}${details ? `: ${details}` : ''}`);
  }
}

const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

export interface LinkOptions {
  /** Time between reads while the headset works on an answer. */
  pollMs?: number;
  /** The headset needs a moment to switch to encrypted messages. */
  settleMs?: number;
  appVersion?: string;
}

/** An encrypted connection to a headset. Requests run one after another. */
export class Link {
  private seq = 0;
  private queue: Promise<unknown> = Promise.resolve();
  private gone = false;
  private joiner = new Joiner();

  private constructor(
    private pipe: Pipe,
    private key: Uint8Array,
    private pollMs: number,
    readonly hello: HelloResponse,
    readonly signed: HelloSignedData,
  ) {
    pipe.closed.then(() => (this.gone = true));
  }

  static async open(pipe: Pipe, { pollMs = 150, settleMs = 400, appVersion = '1' }: LinkOptions = {}): Promise<Link> {
    const pair = nacl.box.keyPair();
    const body = HelloRequest.encode({ publicKey: pair.publicKey, challenge: nacl.randomBytes(16), appId: 'noculus', appVersion });
    await send(pipe, Request.encode({ version: 1, method: Method.HELLO, seq: 0, body }));
    const reply = Response.decode(await receive(pipe, new Joiner(), pollMs, Date.now() + 20_000));
    if (reply.code !== 0 || !reply.body) throw new LinkError('garbled', 'The headset refused the connection');
    const hello = HelloResponse.decode(reply.body);
    const signed = HelloSignedData.decode(hello.signedData);
    if (signed.publicKey?.length !== nacl.box.publicKeyLength) throw new LinkError('garbled', 'The headset sent no usable key');
    await sleep(settleMs);
    return new Link(pipe, nacl.box.before(signed.publicKey, pair.secretKey), pollMs, hello, signed);
  }

  get open() {
    return !this.gone;
  }

  get closed() {
    return this.pipe.closed;
  }

  request(method: Method, body?: Uint8Array, timeoutMs = 20_000): Promise<Uint8Array> {
    const run = this.queue.then(() => this.exchange(method, body, timeoutMs));
    this.queue = run.catch(() => {});
    return run;
  }

  private async exchange(method: Method, body: Uint8Array | undefined, timeoutMs: number): Promise<Uint8Array> {
    if (this.gone) throw new LinkError('closed', 'The connection to the headset ended');
    const seq = ++this.seq;
    const until = Date.now() + timeoutMs;
    await send(this.pipe, this.seal(Request.encode({ version: 1, method, seq, body })));
    for (;;) {
      const reply = Response.decode(this.unseal(await receive(this.pipe, this.joiner, this.pollMs, until)));
      if (reply.seq !== seq) continue; // late answer to a request that timed out
      if (reply.code === 0) return reply.body ?? new Uint8Array();
      const e = reply.body?.length ? ErrorDetails.decode(reply.body) : { code: 0 };
      throw new HeadsetError(e.code ?? 0, e.shown || e.debug || '');
    }
  }

  private seal(data: Uint8Array): Uint8Array {
    const nonce = nacl.randomBytes(nacl.box.nonceLength);
    const box = nacl.box.after(data, nonce, this.key);
    const out = new Uint8Array(nonce.length + box.length);
    out.set(nonce);
    out.set(box, nonce.length);
    return out;
  }

  private unseal(data: Uint8Array): Uint8Array {
    const n = nacl.box.nonceLength;
    const plain = data.length > n ? nacl.box.open.after(data.subarray(n), data.subarray(0, n), this.key) : null;
    if (!plain) {
      void this.close();
      throw new LinkError('garbled', 'A message from the headset could not be decrypted');
    }
    return plain;
  }

  async close() {
    this.gone = true;
    await this.pipe.close().catch(() => {});
  }
}

/** Fails as soon as the connection is gone instead of waiting for a timeout. */
function whileOpen<T>(pipe: Pipe, work: Promise<T>): Promise<T> {
  return Promise.race([
    work,
    pipe.closed.then(() => {
      throw new LinkError('closed', 'The connection to the headset ended');
    }),
  ]);
}

async function send(pipe: Pipe, data: Uint8Array) {
  for (const piece of split(data, pipe.size)) await whileOpen(pipe, pipe.write(piece));
}

async function receive(pipe: Pipe, joiner: Joiner, pollMs: number, until: number): Promise<Uint8Array> {
  for (;;) {
    const piece = await whileOpen(pipe, pipe.read());
    if (isIdle(piece)) {
      if (Date.now() > until) throw new LinkError('timeout', 'The headset did not answer in time');
      await whileOpen(pipe, sleep(pollMs));
      continue;
    }
    let whole;
    try {
      whole = joiner.add(piece);
    } catch (e) {
      throw new LinkError('garbled', (e as Error).message);
    }
    if (whole) return whole;
  }
}
