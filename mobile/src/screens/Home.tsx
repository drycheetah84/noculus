import { View } from 'react-native';
import type { Session } from './SignIn';
import { Button, Icon, Link, Row, Screen, T, color } from '../ui';

export interface Known {
  serial: string;
  name: string;
}

export function Home(p: { session: Session; headsets: Known[]; onOpen: (h: Known) => void; onAdd: () => void; onSignOut: () => void }) {
  return (
    <Screen
      title="Your headsets"
      right={<Link label="Sign out" onPress={p.onSignOut} />}
      footer={<Button label="Set up a headset" onPress={p.onAdd} />}
    >
      <T look="soft">
        Signed in as {p.session.user.username} on {p.session.address.replace(/^https?:\/\//, '')}
      </T>
      {p.headsets.length ? (
        <View style={{ borderTopWidth: 1, borderTopColor: color.line, marginHorizontal: -24, paddingHorizontal: 24 }}>
          {p.headsets.map((h) => (
            <Row key={h.serial} title={h.name} note={h.serial} left={<Icon name="eye" size={28} tint={color.bar} />} onPress={() => p.onOpen(h)} />
          ))}
        </View>
      ) : (
        <T>You haven’t set one up with this account yet. Turn the headset on and keep it next to your phone.</T>
      )}
    </Screen>
  );
}
