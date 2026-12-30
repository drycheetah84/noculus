import { useCallback, useEffect, useState } from 'react';
import { View } from 'react-native';
import { explain } from '../explain';
import { needsPassword, pickAuth, type Headset } from '../headset/headset';
import { WifiAuth, type WifiNetwork } from '../headset/messages';
import { Busy, Button, Field, Icon, Link, Problem, Row, T, WifiIcon, color } from '../ui';

const HIDDEN: WifiNetwork = { ssid: '', auth: [WifiAuth.WPA] };

/** Chooses a network and joins it. `reachable` is false if the server can't be reached from there. */
export function Wifi(p: { headset: Headset; first: boolean; onJoined: (ssid: string, reachable: boolean) => void }) {
  const [networks, setNetworks] = useState<WifiNetwork[] | null>(null);
  const [chosen, setChosen] = useState<WifiNetwork | null>(null);
  const [ssid, setSsid] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');

  const look = useCallback(async () => {
    setNetworks(null);
    setProblem('');
    try {
      const best = new Map<string, WifiNetwork>();
      for (const n of await p.headset.scanWifi()) {
        if ((n.signalLevel ?? 0) >= (best.get(n.ssid)?.signalLevel ?? -1)) best.set(n.ssid, n);
      }
      setNetworks([...best.values()].sort((a, b) => (b.signalLevel ?? 0) - (a.signalLevel ?? 0)));
    } catch (e) {
      setNetworks([]);
      setProblem(explain(e));
    }
  }, [p.headset]);
  useEffect(() => void look(), [look]);

  async function join(n: WifiNetwork) {
    const auth = pickAuth(n.auth);
    const name = n === HIDDEN ? ssid : n.ssid;
    setProblem('');
    setBusy(true);
    try {
      const wifi = {
        ssid: name,
        auth,
        password: needsPassword(auth) ? password : undefined,
        hidden: n === HIDDEN || undefined,
        username: auth === WifiAuth.EAP ? username : undefined,
      };
      const [language, country] = Intl.DateTimeFormat().resolvedOptions().locale.split('-');
      const reachable = await p.headset.joinWifi(
        wifi,
        p.first ? { language, country: country?.length === 2 ? country : undefined } : undefined,
      );
      p.onJoined(name, reachable);
    } catch (e) {
      setProblem(explain(e));
    }
    setBusy(false);
  }

  function choose(n: WifiNetwork) {
    setPassword('');
    setProblem('');
    setChosen(n);
    if (n !== HIDDEN && !needsPassword(pickAuth(n.auth))) void join(n);
  }

  if (chosen) {
    const auth = pickAuth(chosen.auth);
    const secret = needsPassword(auth);
    if (busy && !secret) return <Busy label={`Connecting the headset to ${chosen.ssid}`} />;
    return (
      <View style={{ gap: 16 }}>
        {chosen === HIDDEN ? <Field label="Network name" value={ssid} onChangeText={setSsid} /> : <T look="head">{chosen.ssid}</T>}
        {auth === WifiAuth.EAP && <Field label="Username" value={username} onChangeText={setUsername} />}
        {secret && <Field label="Wi-Fi password" value={password} onChangeText={setPassword} secureTextEntry autoComplete="off" />}
        <Problem>{problem}</Problem>
        <Button
          label={busy ? 'Connecting' : 'Connect'}
          busy={busy}
          disabled={(secret && !password) || (chosen === HIDDEN && !ssid)}
          onPress={() => void join(chosen)}
        />
        {!busy && <Link label="Choose another network" onPress={() => setChosen(null)} />}
      </View>
    );
  }
  if (!networks) return <Busy label="The headset is looking for networks" />;
  return (
    <View style={{ gap: 16 }}>
      <Problem>{problem}</Problem>
      {!networks.length && !problem && <T>The headset found no networks.</T>}
      <View style={{ borderTopWidth: 1, borderTopColor: color.line, marginHorizontal: -24, paddingHorizontal: 24 }}>
        {networks.map((n) => (
          <Row
            key={n.ssid}
            title={n.ssid}
            left={<WifiIcon level={n.signalLevel ?? 0} />}
            right={needsPassword(pickAuth(n.auth)) ? <Icon name="lock" size={20} tint={color.soft} /> : <T look="soft">Open</T>}
            onPress={() => choose(n)}
          />
        ))}
        <Row title="Other network" onPress={() => choose(HIDDEN)} />
      </View>
      <Link label="Search again" onPress={() => void look()} />
    </View>
  );
}
