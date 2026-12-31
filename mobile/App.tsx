import { useFonts } from 'expo-font';
import { StatusBar } from 'expo-status-bar';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AccessibilityInfo, AppState, BackHandler, Pressable, StyleSheet, View } from 'react-native';
import { SafeAreaInsetsContext, SafeAreaProvider, useSafeAreaInsets } from 'react-native-safe-area-context';
import { AppContext, ShownContext, type Page, type Tab } from './src/app';
import { explain } from './src/explain';
import type { Found } from './src/headset/discovery';
import { Headset } from './src/headset/headset';
import { Chats, Thread } from './src/screens/Chats';
import { Find } from './src/screens/Find';
import { CodePage, HeadsetInfo } from './src/screens/HeadsetInfo';
import { HeadsetPage } from './src/screens/HeadsetPage';
import { Home, type Known } from './src/screens/Home';
import { People, PersonPage, Write } from './src/screens/People';
import { PhotoPage, Photos } from './src/screens/Photos';
import { Setup } from './src/screens/Setup';
import { SignIn, type Session } from './src/screens/SignIn';
import { AppPage, Library, ReviewPage, Store } from './src/screens/Store';
import { NewsPage, PrivacyPage, ProfilePage, You, waiting } from './src/screens/You';
import { Server } from './src/server';
import { load, save } from './src/storage';
import { connect } from './src/transport';
import type { News } from './src/types';
import { Busy, Button, Icon, Problem, Screen, T, color, type IconName } from './src/ui';

type Route =
  | { at: 'home' }
  | { at: 'find'; want?: Known }
  | { at: 'connect'; found: Found }
  | { at: 'setup' | 'headset'; found: Found; headset: Headset };

const HOME: Route = { at: 'home' };
const TABS: [Tab, string, IconName][] = [
  ['store', 'Store', 'store'],
  ['headsets', 'Headsets', 'headset'],
  ['chats', 'Messages', 'chat'],
  ['photos', 'Photos', 'photo'],
  ['you', 'You', 'user'],
];
const NOTHING: Record<Tab, Page[]> = { store: [], headsets: [], chats: [], photos: [], you: [] };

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
  const edge = useSafeAreaInsets();
  const [tab, setTab] = useState<Tab>('store');
  const [pages, setPages] = useState(NOTHING);
  const [news, setNews] = useState<News>();
  const [toast, setToast] = useState('');
  const [headsets, setHeadsets] = useState<Known[]>([]);
  const [route, setRoute] = useState<Route>(HOME); // the connection to a headset, over everything else
  const live = useRef<Headset | null>(null);
  const visited = useRef(new Set<Tab>()); // tabs that keep their place

  // ---------- pages ----------

  const now = useRef(tab);
  now.current = tab;
  const open = useCallback((page: Page) => setPages((all) => ({ ...all, [now.current]: [...all[now.current], page] })), []);
  const back = useCallback(() => setPages((all) => ({ ...all, [now.current]: all[now.current].slice(0, -1) })), []);
  const show = useCallback((to: Tab, page?: Page) => {
    setPages((all) => ({ ...all, [to]: page ? [page] : [] }));
    setTab(to);
  }, []);
  const say = useCallback((text: string) => {
    setToast(text);
    AccessibilityInfo.announceForAccessibility(text);
  }, []);
  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(''), 4000);
    return () => clearTimeout(timer);
  }, [toast]);
  const hear = useCallback(() => {
    server.get<News>('/web/notifications').then(setNews, () => {});
  }, [server]);
  useEffect(() => {
    hear();
    const timer = setInterval(() => AppState.currentState !== 'background' && hear(), 30_000);
    return () => clearInterval(timer);
  }, [hear]);
  const signOut = useCallback(() => {
    void server.signOut().catch(() => {});
    void onSignedOut();
  }, [server, onSignedOut]);
  const app = useMemo(() => ({ server, session, open, back, go: show, say, signOut, hear }), [server, session, open, back, show, say, signOut, hear]);

  // ---------- headsets ----------

  const remember = useCallback((h: Known) => {
    setHeadsets((all) => {
      const next = [{ ...all.find((x) => x.serial === h.serial), ...h }, ...all.filter((x) => x.serial !== h.serial)];
      void save('headsets', JSON.stringify(next));
      return next;
    });
  }, []);
  const askHeadsets = useCallback(async () => {
    const theirs = (await server.headsets()).filter((d) => d.serial);
    setHeadsets((all) => [
      ...all.map((h) => ({ ...h, id: theirs.find((d) => d.serial === h.serial)?.id })),
      ...theirs.filter((d) => !all.some((x) => x.serial === d.serial)).map((d) => ({ serial: d.serial, name: d.model || 'Headset', id: d.id })),
    ]);
  }, [server]);
  useEffect(() => {
    server.onExpired = () => void onSignedOut();
    void (async () => {
      const own: Known[] = JSON.parse((await load('headsets')) ?? '[]');
      setHeadsets((all) => [...own, ...all.filter((x) => !own.some((o) => o.serial === x.serial))]);
      await askHeadsets().catch(() => {});
    })();
    return () => {
      server.onExpired = () => {};
    };
  }, [server, askHeadsets, onSignedOut]);

  const go = useCallback((next: Route) => {
    const keep = 'headset' in next ? next.headset : null;
    if (live.current && live.current !== keep) void live.current.close();
    live.current = keep;
    setRoute(next);
  }, []);
  useEffect(() => () => void live.current?.close(), []);
  const home = useCallback(() => {
    go(HOME);
    void askHeadsets().catch(() => {});
  }, [go, askHeadsets]);

  const deep = pages[tab].length;
  useEffect(() => {
    if (route.at === 'home' && !deep && tab === 'store') return;
    const s = BackHandler.addEventListener('hardwareBackPress', () => {
      if (route.at !== 'home') home();
      else if (deep) back();
      else setTab('store');
      return true;
    });
    return () => s.remove();
  }, [route.at, home, deep, back, tab]);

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
  if (route.at !== 'home') {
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

  const page = pages[tab][deep - 1];
  visited.current.add(tab);
  const dots: Partial<Record<Tab, boolean>> = { chats: !!news?.unread_chats, you: waiting(news) > 0 };
  const bar = page?.at !== 'chat';
  const main = (tab: Tab, page?: Page) => {
    if (!page) {
      if (tab === 'store') return <Store />;
      if (tab === 'headsets') return <Home headsets={headsets} onOpen={(want) => go({ at: 'find', want })} onAdd={() => go({ at: 'find' })} onRefresh={() => askHeadsets().catch((e) => say(explain(e)))} />;
      if (tab === 'chats') return <Chats />;
      return tab === 'photos' ? <Photos /> : <You />;
    }
    switch (page.at) {
      case 'app':
        return <AppPage key={page.id} id={page.id} />;
      case 'review':
        return <ReviewPage id={page.id} />;
      case 'library':
        return <Library />;
      case 'headset': {
        const h = headsets.find((x) => x.id === page.id);
        return <HeadsetInfo id={page.id} name={h?.name} onConnect={() => go({ at: 'find', want: h })} />;
      }
      case 'code':
        return <CodePage />;
      case 'chat':
        return <Thread key={page.id} id={page.id} />;
      case 'write':
        return <Write />;
      case 'people':
        return <People />;
      case 'person':
        return <PersonPage key={page.name} name={page.name} />;
      case 'photo':
        return <PhotoPage photo={page.photo} />;
      case 'news':
        return <NewsPage />;
      case 'profile':
        return <ProfilePage />;
      case 'privacy':
        return <PrivacyPage />;
    }
  };
  return (
    <AppContext.Provider value={app}>
      <View style={{ flex: 1, backgroundColor: '#fff' }}>
        <SafeAreaInsetsContext.Provider value={bar ? { ...edge, bottom: 0 } : edge}>
          {TABS.filter(([k]) => k === tab || visited.current.has(k)).map(([k]) =>
            [undefined, ...pages[k]].map((p, i) => {
              const shown = k === tab && i === deep;
              return (
                <View key={`${k}${i}`} style={{ flex: 1, display: shown ? 'flex' : 'none' }}>
                  <ShownContext.Provider value={shown}>{main(k, p)}</ShownContext.Provider>
                </View>
              );
            }),
          )}
        </SafeAreaInsetsContext.Provider>
        {!!toast && (
          <View pointerEvents="none" style={[s.toast, { bottom: edge.bottom + 84 }]}>
            <T style={{ color: '#fff' }}>{toast}</T>
          </View>
        )}
        {bar && (
          <View accessibilityRole="tablist" style={[s.tabs, { paddingBottom: edge.bottom }]}>
            {TABS.map(([k, name, icon]) => (
              <Pressable
                key={k}
                accessibilityRole="tab"
                accessibilityLabel={dots[k] ? `${name}, new` : name}
                accessibilityState={{ selected: k === tab }}
                onPress={() => (k === tab ? show(k) : setTab(k))}
                style={s.tab}
              >
                <View>
                  <Icon name={icon} tint={k === tab ? color.blue : color.soft} />
                  {dots[k] && <View style={s.dot} />}
                </View>
                <T numberOfLines={1} maxFontSizeMultiplier={1.2} style={[s.name, k === tab && { color: color.blue }]}>
                  {name}
                </T>
              </Pressable>
            ))}
          </View>
        )}
      </View>
    </AppContext.Provider>
  );
}

const s = StyleSheet.create({
  tabs: { flexDirection: 'row', borderTopWidth: 1, borderTopColor: color.line, backgroundColor: '#fff' },
  tab: { flex: 1, height: 58, alignItems: 'center', justifyContent: 'center', gap: 2 },
  name: { fontSize: 11, lineHeight: 14, color: color.soft },
  dot: { position: 'absolute', top: -2, right: -4, width: 10, height: 10, borderRadius: 5, backgroundColor: color.bar, borderWidth: 1.5, borderColor: '#fff' },
  toast: { position: 'absolute', left: 24, right: 24, backgroundColor: '#1c1e21', borderRadius: 12, paddingHorizontal: 16, paddingVertical: 12 },
});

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
