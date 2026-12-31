import { useCallback, useEffect, useRef, useState } from 'react';
import { ActivityIndicator, View } from 'react-native';
import { explain } from '../explain';
import type { Headset } from '../headset/headset';
import type { Server } from '../server';
import { Button, Icon, Link, Problem, Row, Screen, T, color } from '../ui';
import { useLost } from '../useLost';
import { Wifi } from './Wifi';

type State = 'waiting' | 'running' | 'done' | { problem: string };
const failed = (s: State): s is { problem: string } => typeof s === 'object';

/** Wi-Fi, certificate and account of a headset that this account has just claimed. */
export function Setup(p: { headset: Headset; server: Server; onDone: () => void; onLost: () => void; onBack: () => void }) {
  const lost = useLost(p.headset);
  const [joined, setJoined] = useState<{ ssid: string; reachable: boolean } | null>(null);
  if (lost) {
    return (
      <Screen title="The connection was lost" onBack={p.onBack} footer={<Button label="Connect again" onPress={p.onLost} />}>
        <T>Keep the headset on and close to your phone. What’s done so far stays done.</T>
      </Screen>
    );
  }
  if (!joined) {
    return (
      <Screen title="Choose a Wi-Fi network" onBack={p.onBack}>
        <Wifi headset={p.headset} first onJoined={(ssid, reachable) => setJoined({ ssid, reachable })} />
        <Link label="Skip for now" onPress={() => setJoined({ ssid: '', reachable: false })} />
      </Screen>
    );
  }
  return <Finish {...p} wifi={joined} onWifi={() => setJoined(null)} />;
}

function Finish(p: { headset: Headset; server: Server; wifi: { ssid: string; reachable: boolean }; onWifi: () => void; onDone: () => void; onBack: () => void }) {
  const { headset, server } = p;
  const online = !!p.wifi.ssid;
  const [certificate, setCertificate] = useState<State>('waiting');
  const [account, setAccount] = useState<State>('waiting');
  const running = useRef(false);

  const run = useCallback(async () => {
    if (running.current) return;
    running.current = true;
    const step = async (set: (s: State) => void, work: () => Promise<void>) => {
      set('running');
      try {
        await work();
        set('done');
      } catch (e) {
        set({ problem: explain(e) });
      }
    };
    setAccount('waiting');
    await step(setCertificate, async () => {
      if (!headset.provisioned) await headset.provision(server);
    });
    if (online) await step(setAccount, () => headset.signIn(server));
    else setAccount({ problem: 'The headset needs Wi-Fi before it can sign in.' });
    running.current = false;
  }, [headset, server, online]);
  useEffect(() => void run(), [run]);

  const over = (s: State) => s === 'done' || failed(s);
  const finished = over(certificate) && over(account);
  const good = certificate === 'done' && account === 'done';
  return (
    <Screen
      title={!finished ? 'Setting up your headset' : good ? 'Your headset is ready' : 'Setup isn’t complete'}
      onBack={finished ? p.onBack : undefined}
      footer={
        finished && (
          <>
            {!good && <Button label="Try again" onPress={() => void run()} />}
            <Button quiet={!good} label={good ? 'Done' : 'Finish later'} onPress={p.onDone} />
          </>
        )
      }
    >
      <View>
        <Line
          title="Wi-Fi"
          state={p.wifi.reachable ? 'done' : { problem: p.wifi.ssid ? `${p.wifi.ssid} is connected, but the headset can’t reach its server from there.` : 'Not connected' }}
          note={p.wifi.ssid}
        />
        <Line title="Device certificate" state={certificate} note={certificate === 'running' ? 'This can take a minute' : ''} />
        <Line title="Your account" state={account} note={account === 'done' ? 'Signed in' : ''} />
      </View>
      {!p.wifi.reachable && finished && !good && <Link label={online ? 'Choose another Wi-Fi network' : 'Choose a Wi-Fi network'} onPress={p.onWifi} />}
      {good && <T>Put the headset on to go through the rest of its setup.</T>}
    </Screen>
  );
}

function Line({ title, state, note }: { title: string; state: State; note?: string }) {
  const mark =
    state === 'running' ? (
      <ActivityIndicator color={color.bar} />
    ) : state === 'done' ? (
      <Icon name="check" tint={color.green} />
    ) : failed(state) ? (
      <Icon name="cross" tint={color.bad} />
    ) : (
      <View style={{ width: 10, height: 10, margin: 7, borderRadius: 5, backgroundColor: '#ced3d9' }} />
    );
  return <Row title={title} note={failed(state) ? state.problem : note} bad={failed(state)} left={<View style={{ width: 24 }}>{mark}</View>} />;
}
