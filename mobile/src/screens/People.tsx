import { useEffect, useState } from 'react';
import { Alert, View } from 'react-native';
import { useAct, useApp, useLoad } from '../app';
import { AppIcon, Avatar, Empty, Lines, Pills, RoundButton, Section, standing } from '../bits';
import type { Party, People as All, Person, Profile } from '../types';
import { Busy, Button, Field, Link, Problem, Row, Screen, T } from '../ui';
import { day, plural } from '../words';

const path = (p: { username: string }) => `/web/people/${encodeURIComponent(p.username)}`;

/** The button that changes how the reader stands to somebody. */
function Follow({ p, done }: { p: Person; done: () => Promise<unknown> }) {
  const { server } = useApp();
  const { busy, act } = useAct();
  const [text, what, quiet] = (
    {
      self: ['', '', true],
      blocked: ['Unblock', 'unblock', true],
      friends: ['Friends', 'unfollow', true],
      following: ['Following', 'unfollow', true],
      requested: ['Requested', 'unfollow', true],
      '': [p.follows_you ? 'Follow back' : 'Follow', 'follow', false],
    } as const
  )[p.you];
  if (!text) return null;
  const run = () => void act('x', async () => (await server.call('POST', `${path(p)}/${what}`, {}), await done()));
  const sure = p.you === 'friends' || p.you === 'following';
  return (
    <Button
      small
      quiet={quiet}
      label={text}
      busy={!!busy}
      onPress={() =>
        sure
          ? Alert.alert(`Unfollow ${p.name}?`, p.private ? 'Their profile is private, so you’d have to ask again later.' : 'You can follow them again any time.', [
              { text: 'Cancel', style: 'cancel' },
              { text: 'Unfollow', style: 'destructive', onPress: run },
            ])
          : run()
      }
    />
  );
}

export function PersonRow({ p, right }: { p: Person; right?: React.ReactNode }) {
  const { open } = useApp();
  return <Row title={p.name} note={standing(p)} left={<Avatar who={p} />} right={right} onPress={() => open({ at: 'person', name: p.username })} />;
}

type List = 'friends' | 'following' | 'followers' | 'blocked';
const NONE: Record<List, string> = {
  friends: 'Nobody yet. You’re friends once you follow each other.',
  following: 'You don’t follow anybody yet.',
  followers: 'Nobody follows you yet.',
  blocked: 'You haven’t blocked anybody.',
};

export function People() {
  const { server, back, say, hear } = useApp();
  const { data: all, problem, reload } = useLoad<All>('/web/people', 30_000);
  const party = useLoad<{ current: Party | null; invited: Party[] }>('/web/party', 30_000);
  const { busy, act } = useAct();
  const [q, setQ] = useState('');
  const [found, setFound] = useState<Person[] | null>(null);
  const [tab, setTab] = useState<List>('friends');
  const again = async () => {
    await Promise.all([reload(), party.reload()]);
    hear();
  };

  useEffect(() => {
    const want = q.trim();
    if (!want) return setFound(null);
    let left = false;
    const timer = setTimeout(() => {
      server.get<{ people: Person[] }>(`/web/people?q=${encodeURIComponent(want)}`).then(
        (r) => !left && setFound(r.people),
        () => !left && setFound([]),
      );
    }, 300);
    return () => {
      left = true;
      clearTimeout(timer);
    };
  }, [q, server]);

  const answer = (p: Person, what: 'accept' | 'decline') => void act(p.id, async () => (await server.call('POST', `${path(p)}/${what}`, {}), await again()));
  return (
    <Screen title="People" onBack={back} onRefresh={again}>
      <Field label="Find somebody" value={q} onChangeText={setQ} placeholder="Name or username" clearButtonMode="while-editing" />
      <Problem>{problem}</Problem>
      {found ? (
        found.length ? (
          <Lines>
            {found.map((p) => (
              <PersonRow key={p.id} p={p} />
            ))}
          </Lines>
        ) : (
          <T look="soft">Nobody by that name. Some people don’t show up in searches.</T>
        )
      ) : !all ? (
        !problem && <Busy label="Loading" />
      ) : (
        <>
          {all.requests.length > 0 && (
            <Section title="Want to follow you">
              {all.requests.map((p) => (
                <View key={p.id} style={{ gap: 10 }}>
                  <PersonRow p={p} />
                  <View style={{ flexDirection: 'row', gap: 10 }}>
                    <Button small label="Accept" busy={busy === p.id} onPress={() => answer(p, 'accept')} />
                    <Button small quiet label="Decline" disabled={busy === p.id} onPress={() => answer(p, 'decline')} />
                  </View>
                </View>
              ))}
            </Section>
          )}
          {party.data && <PartyPanel {...party.data} done={again} />}
          <Pills
            of={(['friends', 'following', 'followers', ...(all.blocked.length ? ['blocked' as const] : [])] as List[]).map((k) => [k, `${k[0].toUpperCase()}${k.slice(1)}${all[k].length ? ` ${all[k].length}` : ''}`])}
            on={tab}
            onPick={setTab}
          />
          {all[tab].length ? (
            <Lines>
              {all[tab].map((p) => (
                <PersonRow
                  key={p.id}
                  p={p}
                  right={
                    tab === 'friends' ? (
                      <Button small quiet label="Invite" busy={busy === p.id} onPress={() => void act(p.id, async () => (await server.call('POST', `/web/party/invite/${encodeURIComponent(p.username)}`, {}), say(`${p.name} is invited to your party`), await party.reload()))} />
                    ) : (
                      <Follow p={p} done={reload} />
                    )
                  }
                />
              ))}
            </Lines>
          ) : (
            <T look="soft">{NONE[tab]}</T>
          )}
          {all.suggested.length > 0 && (
            <Section title="You may know">
              <Lines>
                {all.suggested.slice(0, 6).map((p) => (
                  <PersonRow key={p.id} p={p} right={<Follow p={p} done={reload} />} />
                ))}
              </Lines>
            </Section>
          )}
        </>
      )}
    </Screen>
  );
}

function PartyPanel({ current: c, invited, done }: { current: Party | null; invited: Party[]; done: () => Promise<unknown> }) {
  const { server, open, say } = useApp();
  const { busy, act } = useAct();
  if (!c && !invited.length) return null;
  return (
    <Section title="Party">
      {invited.map((p) => (
        <View key={p.id} style={{ gap: 10 }}>
          <T>{`${p.by?.name ?? 'Somebody'} invites you to a party of ${p.people.length}.`}</T>
          <View style={{ flexDirection: 'row', gap: 10 }}>
            <Button small label="Join" busy={busy === p.id} onPress={() => void act(p.id, async () => (await server.call('POST', `/api/v1/parties/${p.id}/join`, {}), say('You’re in. Your headset connects when you put it on.'), await done()))} />
            <Button small quiet label="Decline" onPress={() => void act(p.id, async () => (await server.call('DELETE', `/web/party/invited/${p.id}`), await done()))} />
          </View>
        </View>
      ))}
      {c && (
        <>
          <Lines>
            {c.people.map((p) => (
              <PersonRow key={p.id} p={p} right={<T look="soft">{p.you === 'self' ? 'You' : 'Joined'}</T>} />
            ))}
            {c.invited.map((p) => (
              <PersonRow key={p.id} p={p} right={<T look="soft">Invited</T>} />
            ))}
          </Lines>
          <View style={{ flexDirection: 'row', gap: 10, flexWrap: 'wrap' }}>
            <Button small quiet label="Party chat" onPress={() => open({ at: 'chat', id: c.chat })} />
            {c.leads && (
              <Button small quiet label={c.open ? 'Close to invited people' : 'Open to everybody'} busy={busy === 'open'} onPress={() => void act('open', async () => (await server.call('PATCH', '/web/party', { open: !c.open }), await done()))} />
            )}
            <Button small quiet label="Leave" busy={busy === 'leave'} onPress={() => void act('leave', async () => (await server.call('POST', '/api/v1/party/leave', {}), await done()))} />
          </View>
        </>
      )}
    </Section>
  );
}

export function PersonPage({ name }: { name: string }) {
  const { server, back, open, say } = useApp();
  const { data: p, problem, reload } = useLoad<Profile>(path({ username: name }));
  const { busy, act } = useAct();
  const [report, setReport] = useState<string | null>(null);
  if (!p) {
    return (
      <Screen title="Person" bare onBack={back}>
        {problem ? <Problem>{problem}</Problem> : <Busy label="Loading" />}
      </Screen>
    );
  }
  if (report !== null) {
    return (
      <Screen title={`Report ${p.name}`} onBack={() => setReport(null)}>
        <Field label="What happened?" value={report} onChangeText={setReport} multiline maxLength={2000} autoCapitalize="sentences" autoCorrect />
        <Button label="Send" disabled={!report.trim()} busy={busy === 'report'} onPress={() => void act('report', async () => (await server.call('POST', `${path(p)}/report`, { reason: report }), setReport(null), say('Reported. An admin reads it.')))} />
      </Screen>
    );
  }
  const blocked = p.you === 'blocked';
  return (
    <Screen title={p.name} bare onBack={back} onRefresh={reload}>
      <View style={{ flexDirection: 'row', gap: 16, alignItems: 'center' }}>
        <Avatar who={p} size={80} />
        <View style={{ flex: 1 }}>
          <T look="title">{p.name}</T>
          <T look="soft">{standing(p)}</T>
          {p.follows_you && p.you !== 'self' && <T look="soft">Follows you</T>}
        </View>
      </View>
      {!!p.biography && <T>{p.biography}</T>}
      {!blocked && <T look="soft">{`${plural(p.followers ?? 0, 'follower')} • follows ${p.following ?? 0} • here since ${day(p.joined)}`}</T>}
      {p.you !== 'self' && (
        <View style={{ flexDirection: 'row', gap: 10, flexWrap: 'wrap' }}>
          <Follow p={p} done={reload} />
          {!blocked && (
            <>
              <Button small quiet label="Message" busy={busy === 'chat'} onPress={() => void act('chat', async () => open({ at: 'chat', id: (await server.call('POST', '/web/chats', { people: [p.username] })).id }))} />
              <Button small quiet label="Invite to party" busy={busy === 'party'} onPress={() => void act('party', async () => (await server.call('POST', `/web/party/invite/${encodeURIComponent(p.username)}`, {}), say(`${p.name} is invited to your party`)))} />
            </>
          )}
        </View>
      )}
      {p.apps.length > 0 && (
        <Section title="You both have">
          <Lines>
            {p.apps.map((a) => (
              <Row key={a.id} title={a.name} left={<AppIcon app={a} size={40} />} onPress={() => open({ at: 'app', id: a.id })} />
            ))}
          </Lines>
        </Section>
      )}
      {p.you !== 'self' && (
        <View style={{ flexDirection: 'row', gap: 24 }}>
          {!blocked && (
            <Link
              label="Block"
              onPress={() =>
                Alert.alert(`Block ${p.name}?`, 'You won’t see or hear from each other, here or in the headset. They aren’t told.', [
                  { text: 'Cancel', style: 'cancel' },
                  { text: 'Block', style: 'destructive', onPress: () => void act('block', async () => (await server.call('POST', `${path(p)}/block`, {}), await reload())) },
                ])
              }
            />
          )}
          <Link label="Report" onPress={() => setReport('')} />
        </View>
      )}
    </Screen>
  );
}

/** Picks people for a new conversation. */
export function Write() {
  const { server, back, open, say } = useApp();
  const { data, problem } = useLoad<All>('/web/people');
  const [picked, setPicked] = useState<string[]>([]);
  const [name, setName] = useState('');
  const { busy, act } = useAct();
  const seen = new Set<string>();
  const known = data ? [...data.friends, ...data.following, ...data.followers].filter((p) => !seen.has(p.id) && seen.add(p.id)) : [];
  return (
    <Screen
      title="New message"
      onBack={back}
      footer={
        <Button
          label="Start"
          disabled={!picked.length}
          busy={!!busy}
          onPress={() =>
            void act('start', async () => {
              const { id } = await server.call('POST', '/web/chats', { people: picked, name: picked.length > 1 ? name : '' });
              back();
              open({ at: 'chat', id });
              if (picked.length > 1) say('Your group is ready');
            })
          }
        />
      }
    >
      <Problem>{problem}</Problem>
      {!data && !problem && <Busy label="Loading" />}
      {data && !known.length && (
        <Empty title="Nobody to write to yet" action={<Button label="Find people" onPress={() => (back(), open({ at: 'people' }))} />}>
          Follow somebody first, or open their profile and tap Message.
        </Empty>
      )}
      {picked.length > 1 && <Field label="Name of the group" value={name} onChangeText={setName} maxLength={100} autoCapitalize="sentences" />}
      {known.length > 0 && (
        <Lines>
          {known.map((p) => {
            const on = picked.includes(p.username);
            const flip = () => setPicked(on ? picked.filter((x) => x !== p.username) : [...picked, p.username]);
            return <Row key={p.id} title={p.name} note={standing(p)} left={<Avatar who={p} />} right={<RoundButton icon={on ? 'check' : 'plus'} filled={on} label={on ? `Leave ${p.name} out` : `Add ${p.name}`} onPress={flip} />} onPress={flip} />;
          })}
        </Lines>
      )}
    </Screen>
  );
}
