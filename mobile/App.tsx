import { useFonts } from 'expo-font';
import { StatusBar } from 'expo-status-bar';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { BackHandler, View } from 'react-native';
import { SafeAreaProvider } from 'react-native-safe-area-context';
import { explain } from './src/explain';
import type { Found } from './src/headset/discovery';
import { Headset } from './src/headset/headset';
import { Find } from './src/screens/Find';
import { HeadsetPage } from './src/screens/HeadsetPage';
import { Home, type Known } from './src/screens/Home';
import { Setup } from './src/screens/Setup';
import { SignIn, type Session } from './src/screens/SignIn';
import { Server, ServerError } from './src/server';
import { load, save } from './src/storage';
import { connect } from './src/transport';
import { Busy, Button, Problem, Screen } from './src/ui';

type Route =
  | { at: 'home' }
  | { at: 'find'; want?: Known }
  | { at: 'connect'; found: Found }
  | { at: 'setup' | 'headset'; found: Found; headset: Headset };

const HOME: Route = { at: 'home' };

export default function App() {
  const [fonts, fontError] = useFonts({
    'Figtree-Regular': require('./assets/Figtree-Regular.ttf'),
    'Figtree-Medium': require('./assets/Figtree-Medium.ttf'),
    'Figtree-SemiBold': require('./assets/Figtree-SemiBold.ttf'),
  });
  const [session, setSession] = useState<Session | null | undefined>(undefined);
  const [address, setAddress] = useState('');

  useEffect(() => {
    void (async () => {
      setAddress((await load('server')) ?? '');
      const s = await load('session');
      setSession(s ? (JSON.parse(s) as Session) : null);
    })();
  }, []);

  const signedIn = useCallback(async (s: Session) => {
    await save('server', s.address);
    await save('session', JSON.stringify(s));
    setAddress(s.address);
    setSession(s);
  }, []);
  const signedOut = useCallback(async () => {
    await save('session', null);
    await save('headsets', null);
    setSession(null);
  }, []);

  const ready = (fonts || fontError) && session !== undefined;
  return (
    <SafeAreaProvider>
      <StatusBar style="dark" />
      {!ready ? (
        <View style={{ flex: 1, backgroundColor: '#fff' }} />
      ) : session ? (
        <Main key={session.token} session={session} onSignedOut={signedOut} />
      ) : (
        <SignIn address={address} onDone={(s) => void signedIn(s)} />
      )}
    </SafeAreaProvider>
  );
}

function Main({ session, onSignedOut }: { session: Session; onSignedOut: () => Promise<void> }) {
  const server = useMemo(() => new Server(session.address, session.token), [session]);
  const [headsets, setHeadsets] = useState<Known[]>([]);
  const [route, setRoute] = useState<Route>(HOME);
  const live = useRef<Headset | null>(null);

  const remember = useCallback((h: Known) => {
    setHeadsets((all) => {
      const next = [h, ...all.filter((x) => x.serial !== h.serial)];
      void save('headsets', JSON.stringify(next));
      return next;
    });
  }, []);

  useEffect(() => {
    void (async () => {
      const own: Known[] = JSON.parse((await load('headsets')) ?? '[]');
      setHeadsets(own);
      try {
        const more = (await server.headsets()).filter((d) => d.serial && !own.some((o) => o.serial === d.serial));
        setHeadsets((all) => [...all, ...more.filter((d) => !all.some((x) => x.serial === d.serial)).map((d) => ({ serial: d.serial, name: d.model || 'Headset' }))]);
      } catch (e) {
        if (e instanceof ServerError && e.status === 401) await onSignedOut();
      }
    })();
  }, [server, onSignedOut]);

  const go = useCallback((next: Route) => {
    const keep = 'headset' in next ? next.headset : null;
    if (live.current && live.current !== keep) void live.current.close();
    live.current = keep;
    setRoute(next);
  }, []);
  useEffect(() => () => void live.current?.close(), []);

  const home = useCallback(() => go(HOME), [go]);
  useEffect(() => {
    if (route.at === 'home') return;
    const s = BackHandler.addEventListener('hardwareBackPress', () => (home(), true));
    return () => s.remove();
  }, [route.at, home]);

  if (route.at === 'home') {
    return (
      <Home
        session={session}
        headsets={headsets}
        onOpen={(want) => go({ at: 'find', want })}
        onAdd={() => go({ at: 'find' })}
        onSignOut={() => {
          void server.signOut().catch(() => {});
          void onSignedOut();
        }}
      />
    );
  }
  if (route.at === 'find') return <Find want={route.want} onPick={(found) => go({ at: 'connect', found })} onBack={home} />;
  if (route.at === 'connect') {
    return (
      <Connect
        found={route.found}
        secret={session.secret}
        onBack={home}
        onReady={(headset, isNew) => {
          remember({ serial: route.found.serial, name: route.found.name });
          go({ at: isNew ? 'setup' : 'headset', found: route.found, headset });
        }}
      />
    );
  }
  const { found, headset } = route;
  const again = () => go({ at: 'find', want: { serial: found.serial, name: found.name } });
  if (route.at === 'setup') return <Setup headset={headset} server={server} onBack={home} onLost={again} onDone={() => go({ at: 'headset', found, headset })} />;
  return (
    <HeadsetPage
      headset={headset}
      server={server}
      name={found.name}
      onRenamed={(name) => {
        remember({ serial: found.serial, name });
        setRoute({ ...route, found: { ...found, name } });
      }}
      onLost={again}
      onBack={home}
    />
  );
}

/** Opens the connection and makes the headset this account's, or proves that it is. */
function Connect(p: { found: Found; secret: string; onReady: (h: Headset, isNew: boolean) => void; onBack: () => void }) {
  const [problem, setProblem] = useState('');
  const [run, setRun] = useState(0);
  const done = useRef(p.onReady);
  done.current = p.onReady;

  useEffect(() => {
    let left = false;
    let headset: Headset | null = null;
    void (async () => {
      try {
        const pipe = await connect(p.found);
        if (left) return void pipe.close();
        try {
          headset = await Headset.connect(pipe);
        } catch (e) {
          await pipe.close().catch(() => {});
          throw e;
        }
        if (left) return void headset.close();
        const isNew = !headset.claimed;
        await headset.unlock(p.secret);
        // A locked headset refuses this, and a wrong clock only matters for new ones.
        await headset.setTime().catch((e) => {
          if (isNew) throw e;
        });
        if (left) return void headset.close();
        done.current(headset, isNew);
      } catch (e) {
        void headset?.close();
        if (!left) setProblem(explain(e));
      }
    })();
    return () => {
      left = true;
    };
  }, [p.found, p.secret, run]);

  return (
    <Screen title={p.found.name} onBack={p.onBack}>
      {problem ? (
        <>
          <Problem>{problem}</Problem>
          <Button label="Try again" onPress={() => (setProblem(''), setRun(run + 1))} />
        </>
      ) : (
        <Busy label="Connecting to the headset" />
      )}
    </Screen>
  );
}
