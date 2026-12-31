import { useEffect, useState } from 'react';
import { Alert, Linking, Switch, View } from 'react-native';
import { useAct, useApp, useLoad } from '../app';
import { AppIcon, Avatar, Dot, Empty, Lines, Pills, Section } from '../bits';
import type { News, Settings } from '../types';
import { Busy, Button, Field, Problem, Row, Screen, T, color } from '../ui';
import { ago, plural } from '../words';

export const waiting = (n?: News) => (n ? n.new + n.tests.length + n.follow_requests : 0);

export function You() {
  const { session, open, signOut } = useApp();
  const { data: me, problem, reload } = useLoad<Settings>('/web/settings');
  const { data: news } = useLoad<News>('/web/notifications', 30_000);
  const new_ = (news?.new ?? 0) + (news?.tests.length ?? 0);
  const host = session.address.replace(/^https?:\/\//, '');
  const web = (path: string) => () => void Linking.openURL(session.address + path);
  return (
    <Screen title="You" bare onRefresh={reload}>
      <View style={{ flexDirection: 'row', gap: 16, alignItems: 'center' }}>
        <Avatar who={{ name: me?.name || session.user.username, photo: me?.photo }} size={72} />
        <View style={{ flex: 1 }}>
          <T look="title">{me?.name || session.user.display_name || session.user.username}</T>
          <T look="soft">{`@${me?.username ?? session.user.username} on ${host}`}</T>
        </View>
      </View>
      {!!me?.biography && <T>{me.biography}</T>}
      <Problem>{problem}</Problem>
      <Lines>
        <Row title="Notifications" note={new_ ? plural(new_, 'new one', 'new ones') : 'Nothing new'} right={new_ ? <Dot /> : undefined} onPress={() => open({ at: 'news' })} />
        <Row title="People" note={news?.follow_requests ? plural(news.follow_requests, 'person wants to follow you', 'people want to follow you') : 'Friends, followers and your party'} right={news?.follow_requests ? <Dot /> : undefined} onPress={() => open({ at: 'people' })} />
        <Row title="Library" note="The apps you have" onPress={() => open({ at: 'library' })} />
      </Lines>
      <Section title="Settings">
        <Lines>
          <Row title="Edit profile" onPress={() => open({ at: 'profile' })} />
          <Row title="Privacy" note="Who sees you and can write to you" onPress={() => open({ at: 'privacy' })} />
          <Row title="Password and sign-ins" note="On the website" onPress={web('/settings')} />
          <Row title="Developer portal" note="On the website" onPress={web('/developer')} />
        </Lines>
      </Section>
      <Button
        label="Sign out"
        quiet
        onPress={() =>
          Alert.alert('Sign out?', 'Your headset stays signed in.', [
            { text: 'Cancel', style: 'cancel' },
            { text: 'Sign out', style: 'destructive', onPress: signOut },
          ])
        }
      />
    </Screen>
  );
}

export function NewsPage() {
  const { server, back, open, say, hear } = useApp();
  const { data: n, problem, reload } = useLoad<News>('/web/notifications');
  const { busy, act } = useAct();
  const fresh = !!n?.new;
  useEffect(() => {
    if (fresh) void server.call('POST', '/web/notifications/read', {}).then(hear, () => {});
  }, [fresh, server, hear]);
  const follow = (link: string) => {
    const [, first, id] = link.split('/');
    if (!id && first !== 'people') return;
    if (first === 'store') open({ at: 'app', id });
    else if (first === 'people') open(id ? { at: 'person', name: decodeURIComponent(id) } : { at: 'people' });
    else if (first === 'chats') open({ at: 'chat', id });
    else void Linking.openURL(server.address + link);
  };
  return (
    <Screen title="Notifications" onBack={back} onRefresh={reload}>
      <Problem>{problem}</Problem>
      {!n && !problem && <Busy label="Loading" />}
      {n && !n.notifications.length && !n.tests.length && <Empty title="Nothing new">Test invitations, replies and requests show up here.</Empty>}
      {n?.tests.map((t) => (
        <View key={t.app.id + t.channel} style={{ gap: 10 }}>
          <View style={{ flexDirection: 'row', gap: 12, alignItems: 'center' }}>
            <AppIcon app={t.app} />
            <T style={{ flex: 1 }}>{`You’re invited to test ${t.app.name}, ${t.channel} builds.`}</T>
          </View>
          <View style={{ flexDirection: 'row', gap: 10 }}>
            <Button
              small
              label="Start testing"
              busy={busy === t.app.id}
              onPress={() => void act(t.app.id, async () => (await server.call('PUT', `/web/apps/${t.app.id}/channel`, { channel: t.channel }), say(`You’re testing ${t.app.name}`), await reload(), open({ at: 'app', id: t.app.id })))}
            />
            <Button small quiet label="Decline" onPress={() => void act(t.app.id, async () => (await server.call('DELETE', `/web/apps/${t.app.id}/channel/${encodeURIComponent(t.channel)}`), await reload()))} />
          </View>
        </View>
      ))}
      {!!n?.notifications.length && (
        <Lines>
          {n.notifications.map((x) => (
            <Row key={x.id} title={x.title} note={[x.text, ago(x.at)].filter(Boolean).join('\n')} right={x.new ? <Dot /> : undefined} onPress={x.link ? () => follow(x.link) : undefined} />
          ))}
        </Lines>
      )}
    </Screen>
  );
}

export function ProfilePage() {
  const { server, back, say, go } = useApp();
  const { data: me, problem } = useLoad<Settings>('/web/settings');
  const [f, setF] = useState<{ name: string; username: string; biography: string } | null>(null);
  const { busy, act } = useAct();
  const v = f ?? me;
  const set = (k: 'name' | 'username' | 'biography') => (t: string) => v && setF({ name: v.name, username: v.username, biography: v.biography, [k]: t });
  return (
    <Screen title="Edit profile" onBack={back}>
      <Problem>{problem}</Problem>
      {v && me ? (
        <>
          <View style={{ flexDirection: 'row', gap: 16, alignItems: 'center' }}>
            <Avatar who={me} size={64} />
            <Button small quiet label={me.photo ? 'Change picture' : 'Pick a picture'} onPress={() => (say('Open a photo, then tap Use as profile picture'), go('photos'))} />
          </View>
          <Field label="Name others see" value={v.name} onChangeText={set('name')} maxLength={60} autoCapitalize="words" />
          <Field label="Username" value={v.username} onChangeText={set('username')} maxLength={30} />
          <Field label="About you" value={v.biography} onChangeText={set('biography')} maxLength={500} multiline autoCapitalize="sentences" autoCorrect />
          <Button
            label="Save"
            disabled={!f || !v.name.trim() || !v.username.trim()}
            busy={busy === 'save'}
            onPress={() => void act('save', async () => (await server.call('PATCH', '/web/settings', { name: v.name.trim(), username: v.username.trim(), biography: v.biography }), say('Saved'), back()))}
          />
        </>
      ) : (
        !problem && <Busy label="Loading" />
      )}
    </Screen>
  );
}

const WORDS: Record<string, string> = { ANYONE: 'Everybody', FOLLOWERS: 'Followers', FRIENDS: 'Friends', SELF: 'Nobody' };

export function PrivacyPage() {
  const { server, back } = useApp();
  const { data: me, problem, reload } = useLoad<Settings>('/web/settings');
  const [picked, setPicked] = useState<Record<string, string>>({});
  const { act } = useAct();
  const save = (key: string, value: string) => {
    setPicked((p) => ({ ...p, [key]: value }));
    void act(key, async () => {
      try {
        await server.call('PATCH', '/web/settings', { privacy: { [key]: value } });
        await reload();
      } finally {
        setPicked(({ [key]: _, ...rest }) => rest);
      }
    });
  };
  return (
    <Screen title="Privacy" onBack={back}>
      <T look="soft">These count in the headset too, and save right away.</T>
      <Problem>{problem}</Problem>
      {!me && !problem && <Busy label="Loading" />}
      {me?.choices.map((c) => {
        const now = picked[c.key] ?? me.privacy[c.key];
        const two = c.values.length <= 2;
        return (
          <View key={c.key} style={{ gap: 8 }}>
            <View style={{ flexDirection: 'row', gap: 16, alignItems: 'center' }}>
              <View style={{ flex: 1 }}>
                <T look="strong">{c.name}</T>
                <T look="soft">{c.about}</T>
              </View>
              {two && <Switch accessibilityLabel={c.name} value={now === 'ON'} onValueChange={(on) => save(c.key, on ? 'ON' : 'OFF')} trackColor={{ true: color.bar }} />}
            </View>
            {!two && <Pills of={c.values.map((x) => [x, WORDS[x] ?? x] as [string, string])} on={now} onPick={(x) => save(c.key, x)} />}
          </View>
        );
      })}
    </Screen>
  );
}
