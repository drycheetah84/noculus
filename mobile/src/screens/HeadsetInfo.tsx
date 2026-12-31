import { useState } from 'react';
import { useAct, useApp, useLoad } from '../app';
import { Lines, Section } from '../bits';
import type { HeadsetInfo as Info } from '../types';
import { Busy, Button, Field, Problem, Row, Screen, T } from '../ui';
import { ago, label } from '../words';

const OPS: Record<string, string> = { INSTALL: 'Install', UPDATE: 'Update', UNINSTALL: 'Remove', CANCEL: 'Cancel', RESTORE_BACKUP: 'Restore the backup of' };

/** What the server knows about a headset, without a connection to it. */
export function HeadsetInfo(p: { id: string; name?: string; onConnect: () => void }) {
  const { back, go } = useApp();
  const { data, problem, reload } = useLoad<{ headsets: Info[] }>('/web/headsets', 15_000);
  const h = data?.headsets.find((x) => x.id === p.id);
  return (
    <Screen title={p.name || h?.model || 'Headset'} onBack={back} onRefresh={reload} footer={<Button label="Connect over Bluetooth" onPress={p.onConnect} />}>
      <Problem>{problem}</Problem>
      {!h && !problem && <Busy label="Loading" />}
      {h && (
        <>
          <T look="soft">Connect to change its Wi-Fi or name, or to see its battery. Keep it awake and close by.</T>
          <Lines>
            <Row title="Model" note={h.model} />
            <Row title="Last seen by the server" note={h.last_seen ? ago(h.last_seen) : 'Never'} />
          </Lines>
          <Section title="Sent to it">
            {h.operations.length ? (
              <Lines>
                {h.operations.map((o, i) => (
                  <Row key={i} title={`${OPS[o.operation] ?? o.operation} ${o.app}`} note={`${o.status === 'PENDING' ? 'Waiting for the headset' : label(o.status)} • ${ago(o.at)}`} />
                ))}
              </Lines>
            ) : (
              <>
                <T look="soft">Nothing lately. Open an app in your library and tap Install on headset.</T>
                <Button label="Open your library" quiet onPress={() => go('you', { at: 'library' })} />
              </>
            )}
          </Section>
        </>
      )}
    </Screen>
  );
}

/** Signs a headset in with the code it shows during setup. */
export function CodePage() {
  const { server, back, say, session } = useApp();
  const [code, setCode] = useState('');
  const [device, setDevice] = useState('');
  const { busy, act } = useAct();
  const clean = code.replace(/[\s-]/g, '').toUpperCase();
  const answer = (action: string) => server.call('POST', '/device', { user_code: clean, action });
  return (
    <Screen title="Enter a headset code" onBack={back}>
      {device ? (
        <>
          <T>{`${device} wants to sign in as ${session.user.username}. Only go on if this code is in your own headset right now.`}</T>
          <Button label="Sign it in" busy={busy === 'yes'} onPress={() => void act('yes', async () => (await answer('approve'), say('Done. The headset goes on by itself.'), back()))} />
          <Button label="That isn’t mine" quiet busy={busy === 'no'} onPress={() => void act('no', async () => (await answer('deny'), say('Refused'), back()))} />
        </>
      ) : (
        <>
          <T look="soft">The headset shows eight letters when it asks you to sign in.</T>
          <Field label="Code" value={code} onChangeText={setCode} placeholder="ABCD-EFGH" autoCapitalize="characters" maxLength={12} />
          <Button label="Next" disabled={clean.length !== 8} busy={busy === 'look'} onPress={() => void act('look', async () => setDevice((await answer('look')).device))} />
        </>
      )}
    </Screen>
  );
}
