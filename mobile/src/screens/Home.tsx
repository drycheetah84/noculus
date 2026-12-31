import { Button, Icon, Row, Screen, T, color } from '../ui';
import { Lines } from '../bits';
import { useApp } from '../app';

export interface Known {
  serial: string;
  name: string;
  /** What the server calls it, if the server knows it. */
  id?: string;
}

export function Home(p: { headsets: Known[]; onOpen: (h: Known) => void; onAdd: () => void; onRefresh: () => Promise<unknown> }) {
  const { open } = useApp();
  return (
    <Screen title="Your headsets" onRefresh={p.onRefresh}>
      {p.headsets.length ? (
        <Lines>
          {p.headsets.map((h) => (
            <Row key={h.serial} title={h.name} note={h.serial} left={<Icon name="headset" size={32} tint={color.bar} />} onPress={() => (h.id ? open({ at: 'headset', id: h.id }) : p.onOpen(h))} />
          ))}
        </Lines>
      ) : (
        <T>You haven’t set one up with this account yet. Turn the headset on and keep it next to your phone.</T>
      )}
      <Button label="Set up a headset" onPress={p.onAdd} />
      <Button label="Enter a headset code" quiet onPress={() => open({ at: 'code' })} />
    </Screen>
  );
}
