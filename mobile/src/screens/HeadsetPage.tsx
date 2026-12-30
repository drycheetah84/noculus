import { useCallback, useEffect, useState } from 'react';
import { AppState, View } from 'react-native';
import { explain } from '../explain';
import type { Headset } from '../headset/headset';
import type { HeadsetStatus, HeadsetVersion, WifiStatus } from '../headset/messages';
import type { Server } from '../server';
import { Busy, Button, Field, Problem, Row, Screen } from '../ui';
import { useLost } from '../useLost';
import { Wifi } from './Wifi';

interface Shown {
  status: HeadsetStatus;
  wifi: WifiStatus;
  version: HeadsetVersion;
}

export function HeadsetPage(p: {
  headset: Headset;
  server: Server;
  name: string;
  onRenamed: (name: string) => void;
  onLost: () => void;
  onBack: () => void;
}) {
  const { headset, server } = p;
  const [page, setPage] = useState<'main' | 'wifi' | 'name'>('main');
  const [shown, setShown] = useState<Shown | null>(null);
  const [busy, setBusy] = useState('');
  const [problem, setProblem] = useState('');
  const lost = useLost(headset);
  const [name, setName] = useState(p.name);

  const refresh = useCallback(async () => {
    try {
      setShown({ status: await headset.status(), wifi: await headset.wifi(), version: await headset.version() });
    } catch (e) {
      if (headset.open) setProblem(explain(e));
    }
  }, [headset]);

  useEffect(() => {
    if (page !== 'main' || busy || lost) return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    const loop = async () => {
      if (AppState.currentState !== 'background') await refresh();
      if (!stopped) timer = setTimeout(loop, 5000);
    };
    void loop();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [page, busy, lost, refresh]);

  async function act(label: string, work: () => Promise<unknown>) {
    setProblem('');
    setBusy(label);
    try {
      await work();
    } catch (e) {
      if (headset.open) setProblem(explain(e));
    }
    setBusy('');
  }

  if (page === 'wifi' && !lost) {
    return (
      <Screen title="Wi-Fi of the headset" onBack={() => setPage('main')}>
        <Wifi
          headset={headset}
          first={!shown?.status.setupDone}
          onJoined={(ssid, reachable) => {
            setProblem(reachable ? '' : `${ssid} is connected, but the headset can’t reach its server from there.`);
            setPage('main');
          }}
        />
      </Screen>
    );
  }
  if (page === 'name' && !lost) {
    const clean = name.trim();
    return (
      <Screen title="Name" onBack={() => setPage('main')}>
        <Field label="Name of the headset" value={name} onChangeText={setName} maxLength={40} autoCapitalize="words" />
        <Problem>{problem}</Problem>
        <Button
          label="Save"
          busy={!!busy}
          disabled={!clean}
          onPress={() =>
            void act('Saving', async () => {
              await headset.rename(clean);
              p.onRenamed(clean);
              setPage('main');
            })
          }
        />
      </Screen>
    );
  }

  const st = shown?.status;
  const signedIn = st?.signedIn || st?.signedInMeta;
  const hands = [st?.primaryConnected && st.primaryBattery, st?.secondaryConnected && st.secondaryBattery].filter((x) => typeof x === 'number');
  return (
    <Screen
      title={p.name}
      onBack={p.onBack}
      footer={lost ? <Button label="Connect again" onPress={p.onLost} /> : undefined}
    >
      {lost && <Problem>The connection to the headset was lost.</Problem>}
      {!lost && headset.locked && <Problem>The headset is locked. Put it on and enter its unlock pattern, then connect again.</Problem>}
      <Problem>{problem}</Problem>
      {!lost && busy ? <Busy label={busy} /> : !lost && !shown && !problem && <Busy label="Asking the headset how it is" />}
      {shown && st && (
        <View>
          <Row title="Battery" note={st.battery === undefined ? 'Unknown' : `${st.battery} %${st.charging ? ', charging' : ''}`} />
          <Row
            title="Wi-Fi"
            note={
              !st.wifiConnected
                ? 'Not connected'
                : `${shown.wifi.network?.ssid || 'Connected'}${st.serverReachable ? '' : ', but its server can’t be reached'}`
            }
            bad={st.wifiConnected && !st.serverReachable}
            onPress={busy || lost ? undefined : () => setPage('wifi')}
          />
          <Row
            title="Device certificate"
            note={headset.provisioned ? 'Installed' : 'Missing. Tap to install it.'}
            onPress={
              headset.provisioned || busy || lost ? undefined : () => void act('Installing the certificate', () => headset.provision(server))
            }
          />
          <Row
            title="Account"
            note={signedIn ? 'Signed in' : 'Nobody is signed in. Tap to use your account.'}
            onPress={signedIn || busy || lost ? undefined : () => void act('Signing in on the headset', () => headset.signIn(server))}
          />
          {hands.length > 0 && <Row title="Controllers" note={hands.map((b) => `${b} %`).join(' and ')} />}
          <Row title="Name" note={p.name} onPress={busy || lost ? undefined : () => (setName(p.name), setProblem(''), setPage('name'))} />
          <Row title="System" note={[shown.version.display, shown.version.incremental].filter(Boolean).join(', build ')} />
          <Row title="Serial number" note={shown.version.serial} />
        </View>
      )}
    </Screen>
  );
}
