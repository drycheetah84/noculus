// The Noculus server.
export interface User {
  id: string;
  username: string;
  display_name?: string;
}

export class ServerError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

const PRIVATE_IP = /^(127|10|192\.168|169\.254|172\.(1[6-9]|2\d|3[01]))(\.\d{1,3})+$/;
const PRIVATE_IP6 = /^\[(::1|f[cd][0-9a-f]{2}:[0-9a-f:]*|fe80:[0-9a-f:]*)\]$/i;
const LOCAL_NAME = /^([^.[]+|.+\.(local|lan|home\.arpa))$/i;
const isNear = (host: string) => PRIVATE_IP.test(host) || PRIVATE_IP6.test(host) || LOCAL_NAME.test(host);

/** Turns what somebody typed into the server's address. */
export function serverAddress(typed: string): string {
  const s = typed.trim();
  if (!s) throw new Error('Enter the address of your Noculus server.');
  const m = /^(?:(https?):\/\/)?(\[[0-9a-f:]+\]|[^\s/:?#@]+)(:\d{1,5})?(?:[/?#].*)?$/i.exec(s);
  if (!m) throw new Error('This isn’t a valid server address.');
  const [, scheme, host, port = ''] = m;
  const near = isNear(host);
  if (scheme?.toLowerCase() === 'http' && !near) {
    throw new Error('Outside your own network the server needs an https:// address. Your password would be readable otherwise.');
  }
  return `${scheme?.toLowerCase() ?? (near ? 'http' : 'https')}://${host.toLowerCase()}${port}`;
}

export class Server {
  constructor(
    readonly address: string,
    public token = '',
  ) {}

  static async signIn(address: string, login: string, password: string): Promise<{ server: Server; user: User }> {
    const server = new Server(address);
    const r = await server.call('POST', '/api/v1/auth/login', { email: login.trim(), password });
    server.token = r.access_token;
    return { server, user: r.user };
  }

  static async register(
    address: string,
    f: { email: string; username: string; password: string; invite_code?: string },
  ): Promise<{ server: Server; user: User }> {
    const server = new Server(address);
    const r = await server.call('POST', '/api/v1/auth/register', { ...f, email: f.email.trim(), username: f.username.trim(), display_name: f.username.trim() });
    server.token = r.access_token;
    return { server, user: r.user };
  }

  async signOut() {
    await this.call('POST', '/api/v1/auth/logout', {});
  }

  me(): Promise<{ user: User }> {
    return this.call('GET', '/api/v1/me');
  }

  async headsets(): Promise<{ id: string; serial: string; model: string; last_seen_at: string | null }[]> {
    return (await this.call('GET', '/api/v1/me/devices')).devices;
  }

  /** The account's own secret, as hex: whoever knows it is accepted by its headsets. */
  async headsetSecret(): Promise<string> {
    const r = await this.call('POST', '/graphql', { doc: '{viewer{user{device_secret}}}' });
    const s = r.data?.viewer?.user?.device_secret;
    if (typeof s !== 'string' || !s) throw new ServerError(200, 'The server sent no headset key for this account.');
    return s;
  }

  headsetTokens(): Promise<{ user_id: string; meta_access_token: string; horizon_access_token: string }> {
    return this.call('POST', '/api/v1/me/headset-tokens', {});
  }

  async registrationChallenge(request: string): Promise<string> {
    const r = await this.call('POST', '/remote_provisioning_registration_request', {
      access_token: this.token,
      registration_challenge_request_pkg: request,
    });
    return r.registration_challenge_pkg;
  }

  async register(pkg: string, drkCert?: string): Promise<string> {
    const r = await this.call('POST', '/remote_provisioning_register', {
      access_token: this.token,
      registration_pkg: pkg,
      drk_cert: drkCert,
      skip_pairing_cert: true,
    });
    return r.device_identity_cert_pkg;
  }

  private async call(method: string, path: string, body?: object): Promise<any> {
    const stop = new AbortController();
    const timer = setTimeout(() => stop.abort(), 20_000);
    let res: globalThis.Response;
    let text: string;
    try {
      res = await fetch(this.address + path, {
        method,
        signal: stop.signal,
        credentials: 'omit',
        headers: {
          Accept: 'application/json',
          ...(body ? { 'Content-Type': 'application/json' } : {}),
          ...(this.token ? { Authorization: `Bearer ${this.token}` } : {}),
        },
        body: body && JSON.stringify(body),
      });
      text = await res.text();
    } catch {
      throw new ServerError(0, `Can’t reach ${this.address}. Check the address and your connection.`);
    } finally {
      clearTimeout(timer);
    }
    let json: any;
    try {
      json = JSON.parse(text);
    } catch {
      throw new ServerError(res.status, `${this.address} doesn’t answer like a Noculus server.`);
    }
    if (!res.ok || json.error) throw new ServerError(res.status, json.error?.message ?? `The server answered with ${res.status}.`);
    return json;
  }
}
