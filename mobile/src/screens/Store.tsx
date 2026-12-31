import { useMemo, useState } from 'react';
import { Alert, Linking, Pressable, ScrollView, Share, StyleSheet, View, useWindowDimensions } from 'react-native';
import { useAct, useApp, useLoad } from '../app';
import { AppIcon, Empty, Lines, Picture, Pills, STATES, Section, Stars, about } from '../bits';
import type { AppCard, AppFull, HeadsetInfo } from '../types';
import { Busy, Button, Field, Link, Problem, Row, Screen, T, color } from '../ui';
import { ago, day, label, plural, size } from '../words';

export function AppRow({ app }: { app: AppCard }) {
  const { open } = useApp();
  const rating = app.ratings ? `${app.rating!.toFixed(1)} ★  ` : '';
  return <Row title={app.name} note={`${rating}${about(app) || app.short}\n${STATES[app.state]}`} left={<AppIcon app={app} />} onPress={() => open({ at: 'app', id: app.id })} />;
}

export function Store() {
  const { open } = useApp();
  const { data, problem, reload } = useLoad<{ apps: AppCard[] }>('/web/apps');
  const [q, setQ] = useState('');
  const [cat, setCat] = useState('');
  const { width } = useWindowDimensions();
  const apps = data?.apps;
  const cats = useMemo(() => [...new Set((apps ?? []).map((a) => a.category).filter(Boolean))].sort(), [apps]);
  const want = q.trim().toLowerCase();
  const shown = (apps ?? [])
    .filter((a) => (want ? [a.name, a.developer, a.short, a.category].some((t) => t?.toLowerCase().includes(want)) : !cat || a.category === cat))
    .sort((a, b) => b.added.localeCompare(a.added));
  const lead = want || cat ? [] : shown.filter((a) => a.hero).slice(0, 6);
  const wide = Math.min(width - 48, 420);

  return (
    <Screen title="Store" onRefresh={reload}>
      <Field label="Search" value={q} onChangeText={setQ} placeholder="Apps, games and more" returnKeyType="search" clearButtonMode="while-editing" />
      <Problem>{problem}</Problem>
      {!apps && !problem && <Busy label="Loading the store" />}
      {apps?.length === 0 && <Empty title="There are no apps yet">Apps show up here once an admin adds them.</Empty>}
      {lead.length > 0 && (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} snapToInterval={wide + 12} decelerationRate="fast" style={{ marginHorizontal: -24, flexGrow: 0 }} contentContainerStyle={{ gap: 12, paddingHorizontal: 24 }}>
          {lead.map((a) => (
            <Pressable key={a.id} accessibilityRole="button" accessibilityLabel={a.name} onPress={() => open({ at: 'app', id: a.id })} style={{ width: wide, gap: 8 }}>
              <Picture uri={a.hero} style={{ width: wide, height: (wide * 9) / 16, borderRadius: 16 }} instead={<View style={[s.blank, { width: wide, height: (wide * 9) / 16 }]}><AppIcon app={a} size={72} /></View>} />
              <T look="strong">{a.name}</T>
            </Pressable>
          ))}
        </ScrollView>
      )}
      {cats.length > 1 && !want && <Pills of={[['', 'All'], ...cats.map((c) => [c, label(c)] as [string, string])]} on={cat} onPick={setCat} />}
      {shown.length > 0 ? (
        <Lines>
          {shown.map((a) => (
            <AppRow key={a.id} app={a} />
          ))}
        </Lines>
      ) : (
        !!apps?.length && <T look="soft">No app matches. Try another word.</T>
      )}
    </Screen>
  );
}

export function Library() {
  const { back, go } = useApp();
  const { data, problem, reload } = useLoad<{ apps: AppCard[] }>('/web/library');
  return (
    <Screen title="Your library" onBack={back} onRefresh={reload}>
      <Problem>{problem}</Problem>
      {!data && !problem && <Busy label="Loading your library" />}
      {data?.apps.length === 0 && (
        <Empty title="Nothing here yet" action={<Button label="Browse the store" onPress={() => go('store')} />}>
          Apps you get show up here and in your headset.
        </Empty>
      )}
      {!!data?.apps.length && (
        <Lines>
          {data.apps.map((a) => (
            <AppRow key={a.id} app={a} />
          ))}
        </Lines>
      )}
    </Screen>
  );
}

export function AppPage({ id }: { id: string }) {
  const { server, session, back, open, go, say } = useApp();
  const { data: a, problem, reload } = useLoad<AppFull>(`/web/apps/${id}`);
  const { data: own } = useLoad<{ headsets: HeadsetInfo[] }>('/web/headsets');
  const { busy, act } = useAct();
  const [whole, setWhole] = useState(false);
  const [on, setOn] = useState('');
  const { width } = useWindowDimensions();
  if (!a) {
    return (
      <Screen title="App" bare onBack={back}>
        {problem ? <Problem>{problem}</Problem> : <Busy label="Loading the app" />}
      </Screen>
    );
  }
  const headsets = own?.headsets ?? [];
  const target = headsets.find((h) => h.id === on) ?? headsets[0];
  const pictures = [a.hero, ...(a.screenshots ?? [])].filter(Boolean);
  const wide = Math.min(width - 48, 420);
  const channel = (c: string) =>
    act('channel', async () => {
      await server.call('PUT', `/web/apps/${a.id}/channel`, { channel: c });
      say(c === 'LIVE' ? 'You get the released version again' : `You get ${c} builds now`);
      await reload();
    });

  const buttons = () => {
    if (a.state === 'soon') return <Button label="Coming soon" disabled onPress={() => {}} />;
    if (a.state === 'ask') {
      return (
        <>
          <Button
            label={a.asked ? 'Asked for' : 'Ask for it'}
            disabled={a.asked}
            busy={busy === 'ask'}
            onPress={() => void act('ask', async () => (await server.call('POST', `/web/apps/${a.id}/ask`, {}), say('Asked. You’ll hear when they answer.'), await reload()))}
          />
          <T look="soft">Its team decides who gets this one.</T>
        </>
      );
    }
    if (a.state === 'test') return a.channels.map((c) => <Button key={c} label={`Test the ${c} build`} busy={busy === 'channel'} onPress={() => void channel(c)} />);
    if (a.state === 'get') {
      return <Button label="Get" busy={busy === 'get'} onPress={() => void act('get', async () => (await server.call('POST', `/web/apps/${a.id}/claim`, {}), say(`${a.name} is in your library`), await reload()))} />;
    }
    if (!a.installable) return <Button label="No download yet" disabled onPress={() => {}} />;
    if (!target) return <Button label="Set up a headset" onPress={() => go('headsets')} />;
    return (
      <>
        {headsets.length > 1 && <Pills of={headsets.map((h) => [h.id, `${h.model} …${h.serial_end}`])} on={target.id} onPick={setOn} />}
        <Button
          label="Install on headset"
          busy={busy === 'install'}
          onPress={() =>
            void act('install', async () => {
              await server.call('POST', '/api/v1/me/remote-installs', { device_id: target.id, app_id: a.id });
              say('Sent. Your headset installs it the next time it checks in.');
            })
          }
        />
        <Button
          label="Start on headset"
          quiet
          busy={busy === 'start'}
          onPress={() =>
            void act('start', async () => {
              await server.call('POST', '/api/v1/me/remote-launches', { app_id: a.id });
              say('Sent. Put your headset on.');
            })
          }
        />
        <Button
          label="Remove from headset"
          quiet
          busy={busy === 'remove'}
          onPress={() =>
            Alert.alert(`Remove ${a.name}?`, 'The headset removes the app and what it saved. It stays in your library.', [
              { text: 'Cancel', style: 'cancel' },
              {
                text: 'Remove',
                style: 'destructive',
                onPress: () =>
                  void act('remove', async () => {
                    await server.call('POST', '/api/v1/me/remote-installs', { device_id: target.id, app_id: a.id, operation: 'UNINSTALL' });
                    say('Sent to your headset');
                  }),
              },
            ])
          }
        />
      </>
    );
  };

  return (
    <Screen title={a.name} bare onBack={back} onRefresh={reload} right={<Link label="Share" onPress={() => void Share.share({ message: `${session.address}/store/${a.id}` }).catch(() => {})} />}>
      <View style={{ flexDirection: 'row', gap: 16, alignItems: 'center' }}>
        <AppIcon app={a} size={80} />
        <View style={{ flex: 1, gap: 2 }}>
          <T look="title">{a.name}</T>
          <T look="soft">{about(a)}</T>
          {!!a.ratings && (
            <View style={{ flexDirection: 'row', gap: 8, alignItems: 'center' }}>
              <Stars n={a.rating ?? 0} />
              <T look="soft">{plural(a.ratings, 'rating')}</T>
            </View>
          )}
        </View>
      </View>
      <View style={{ gap: 10 }}>{buttons()}</View>
      {a.state === 'owned' && a.channels.length > 0 && (
        <View style={{ gap: 8 }}>
          <T look="strong">Version you get</T>
          <Pills of={[['LIVE', 'Released'], ...a.channels.map((c) => [c, `${c} test`] as [string, string])]} on={a.channel} onPick={(c) => void channel(c)} />
        </View>
      )}
      {pictures.length > 0 && (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ marginHorizontal: -24, flexGrow: 0 }} contentContainerStyle={{ gap: 12, paddingHorizontal: 24 }}>
          {pictures.map((u, i) => (
            <Picture key={`${i}${u}`} uri={u} label={`Picture ${i + 1} of ${a.name}`} style={{ width: wide, height: (wide * 9) / 16, borderRadius: 16 }} />
          ))}
        </ScrollView>
      )}
      <View style={{ gap: 4 }}>
        <T numberOfLines={whole ? undefined : 6}>{a.description || 'No description yet.'}</T>
        {!whole && (a.description?.length ?? 0) > 240 && (
          <View style={{ alignSelf: 'flex-start' }}>
            <Link label="More" onPress={() => setWhole(true)} />
          </View>
        )}
      </View>
      <Section title="Reviews" right={a.state === 'owned' && <Link label={a.my_review ? 'Edit yours' : 'Write one'} onPress={() => open({ at: 'review', id: a.id })} />}>
        {a.reviews.length ? (
          a.reviews.map((r, i) => (
            <View key={i} style={s.review}>
              <View style={{ flexDirection: 'row', gap: 8, alignItems: 'center' }}>
                <T look="strong">{r.by}</T>
                <T look="soft">{ago(r.date)}</T>
              </View>
              <Stars n={r.score} />
              {!!r.title && <T look="strong">{r.title}</T>}
              {!!r.text && <T>{r.text}</T>}
              {!!r.reply && <T look="soft">{`Reply from ${a.developer || 'the developer'}: ${r.reply}`}</T>}
            </View>
          ))
        ) : (
          <T look="soft">Nobody wrote one yet.</T>
        )}
      </Section>
      <Section title="Details">
        <Lines>
          {!!a.version && <Row title="Version" note={a.version} />}
          {!!a.size && <Row title="Size" note={size(a.size)} />}
          <Row title="Updated" note={day(a.updated)} />
          <Row title="Package" note={a.package} />
          <Row title="Open on the website" onPress={() => void Linking.openURL(`${session.address}/store/${a.id}`)} />
        </Lines>
      </Section>
    </Screen>
  );
}

export function ReviewPage({ id }: { id: string }) {
  const { server, back, say } = useApp();
  const old = (server.seen.get(`/web/apps/${id}`) as AppFull | undefined)?.my_review;
  const [n, setN] = useState(old?.score ?? 0);
  const [title, setTitle] = useState(old?.title ?? '');
  const [text, setText] = useState(old?.text ?? '');
  const { busy, act } = useAct();
  return (
    <Screen title="Your review" onBack={back}>
      <Stars n={n} size={36} onPick={setN} />
      <Field label="Title" value={title} onChangeText={setTitle} maxLength={200} autoCapitalize="sentences" />
      <Field label="What was it like?" value={text} onChangeText={setText} maxLength={5000} multiline autoCapitalize="sentences" autoCorrect />
      <Button label="Post review" disabled={!n} busy={busy === 'post'} onPress={() => void act('post', async () => (await server.call('PUT', `/web/apps/${id}/review`, { stars: n, title, text }), say('Thanks for your review'), back()))} />
      {old && <Button label="Delete it" quiet busy={busy === 'delete'} onPress={() => void act('delete', async () => (await server.call('DELETE', `/web/apps/${id}/review`), say('Review deleted'), back()))} />}
    </Screen>
  );
}

const s = StyleSheet.create({
  blank: { borderRadius: 16, backgroundColor: color.well, alignItems: 'center', justifyContent: 'center' },
  review: { gap: 6, paddingBottom: 16, borderBottomWidth: 1, borderBottomColor: color.line },
});
