import { useState } from 'react';
import { View } from 'react-native';
import { explain } from '../explain';
import { DEFAULT_SERVER, Server, serverAddress, type User } from '../server';
import { Button, Field, Link, Problem, Screen, T } from '../ui';

export interface Session {
  address: string;
  token: string;
  user: User;
  secret: string;
}

export function SignIn({ address, onDone }: { address: string; onDone: (s: Session) => void }) {
  const [fresh, setFresh] = useState(false);
  const [f, setF] = useState({ server: address || DEFAULT_SERVER, login: '', email: '', password: '' });
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  const set = (k: keyof typeof f) => (v: string) => setF((o) => ({ ...o, [k]: v }));

  async function submit() {
    setProblem('');
    setBusy(true);
    try {
      const at = serverAddress(f.server);
      const { server, user } = fresh
        ? await Server.register(at, { email: f.email, username: f.login, password: f.password })
        : await Server.signIn(at, f.login, f.password);
      onDone({ address: at, token: server.token, user, secret: await server.headsetSecret() });
    } catch (e) {
      setProblem(explain(e));
      setBusy(false);
    }
  }

  const ready = f.server && f.login && f.password && (!fresh || f.email);
  return (
    <Screen title={fresh ? 'Create your account' : 'Sign in'}>
      <View style={{ gap: 16 }}>
        <Field label="Server" value={f.server} onChangeText={set('server')} placeholder="noculus.example.com" keyboardType="url" />
        {fresh && <Field label="Email" value={f.email} onChangeText={set('email')} keyboardType="email-address" autoComplete="email" />}
        <Field
          label={fresh ? 'Username' : 'Email or username'}
          value={f.login}
          onChangeText={set('login')}
          autoComplete="username"
        />
        <Field
          label="Password"
          value={f.password}
          onChangeText={set('password')}
          secureTextEntry
          autoComplete={fresh ? 'new-password' : 'current-password'}
          onSubmitEditing={() => !fresh && ready && !busy && void submit()}
        />
      </View>
      <Problem>{problem}</Problem>
      <Button label={fresh ? 'Create account' : 'Sign in'} onPress={submit} busy={busy} disabled={!ready} />
      <Link label={fresh ? 'I already have an account' : 'Create an account'} onPress={() => (setFresh(!fresh), setProblem(''))} />
    </Screen>
  );
}
