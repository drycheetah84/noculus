import { useCallback, useContext, useEffect, useRef, useState } from 'react';
import { Alert, AppState, FlatList, KeyboardAvoidingView, Platform, Pressable, StyleSheet, TextInput, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { ShownContext, useApp, useLoad } from '../app';
import { Avatar, Dot, Empty, Lines, RoundButton } from '../bits';
import { explain } from '../explain';
import type { Chat, ChatLine, Message } from '../types';
import { Busy, Button, Icon, Link, Problem, Row, Screen, T, color } from '../ui';
import { ago, day, time } from '../words';

export function Chats() {
  const { open } = useApp();
  const { data, problem, reload } = useLoad<{ chats: ChatLine[] }>('/web/chats', 10_000);
  return (
    <Screen title="Messages" onRefresh={reload} right={<RoundButton icon="plus" label="New message" onPress={() => open({ at: 'write' })} />}>
      <Problem>{problem}</Problem>
      {!data && !problem && <Busy label="Loading your messages" />}
      {data?.chats.length === 0 && (
        <Empty title="No messages yet" action={<Button label="New message" onPress={() => open({ at: 'write' })} />}>
          Write to somebody here and it shows up in their headset too.
        </Empty>
      )}
      {!!data?.chats.length && (
        <Lines>
          {data.chats.map((c) => (
            <Row
              key={c.id}
              title={c.name}
              note={`${c.mine ? 'You: ' : ''}${c.last || 'No messages yet'}`.replace(/\s+/g, ' ').slice(0, 80)}
              left={<Avatar who={{ name: c.name, photo: c.picture, online: c.direct && c.people.some((p) => p.you !== 'self' && p.online) }} />}
              right={
                <View style={{ alignItems: 'flex-end', gap: 6 }}>
                  <T look="soft">{ago(c.at)}</T>
                  {c.unread && <Dot />}
                </View>
              }
              onPress={() => open({ at: 'chat', id: c.id })}
            />
          ))}
        </Lines>
      )}
    </Screen>
  );
}

export function Thread({ id }: { id: string }) {
  const { server, back, open, say, hear } = useApp();
  const edge = useSafeAreaInsets();
  const [chat, setChat] = useState<(Chat & { closed: boolean }) | null>(null);
  const [messages, setMessages] = useState<Message[]>([]);
  const [problem, setProblem] = useState('');
  const [text, setText] = useState('');
  const [sending, setSending] = useState(false);
  const last = useRef(0);
  const asking = useRef(false);
  const shown = useContext(ShownContext);

  const poll = useCallback(async () => {
    if (asking.current) return;
    asking.current = true;
    try {
      const c = await server.get<Chat & { closed: boolean; messages: Message[] | null }>(`/web/chats/${id}?after=${last.current}`);
      const fresh = (c.messages ?? []).filter((m) => m.id > last.current);
      if (fresh.length) {
        last.current = fresh[fresh.length - 1].id;
        setMessages((all) => [...all, ...fresh]);
        hear();
      }
      setChat(c);
      setProblem('');
    } catch (e) {
      setProblem(explain(e));
    }
    asking.current = false;
  }, [server, id, hear]);

  useEffect(() => {
    if (!shown) return;
    void poll();
    const timer = setInterval(() => AppState.currentState !== 'background' && void poll(), 3000);
    return () => clearInterval(timer);
  }, [poll, shown]);

  async function send() {
    const t = text;
    if (!t.trim() || sending) return;
    setSending(true);
    setText('');
    try {
      await server.call('POST', `/web/chats/${id}`, { text: t });
      await poll();
    } catch (e) {
      setText(t);
      say(explain(e));
    }
    setSending(false);
  }

  const who = new Map(chat?.people.map((p) => [p.id, p]));
  const other = chat?.direct ? chat.people.find((p) => p.you !== 'self') : undefined;
  const leave = () =>
    Alert.alert(`Leave ${chat?.name}?`, 'Somebody in the group has to add you again if you want to come back.', [
      { text: 'Cancel', style: 'cancel' },
      { text: 'Leave', style: 'destructive', onPress: () => void server.call('DELETE', `/web/chats/${id}`).then(back, (e) => say(explain(e))) },
    ]);

  return (
    <KeyboardAvoidingView behavior={Platform.OS === 'ios' ? 'padding' : 'height'} style={{ flex: 1, backgroundColor: '#fff', paddingTop: edge.top }}>
      <View style={s.top}>
        <Pressable accessibilityRole="button" accessibilityLabel="Back" onPress={back} hitSlop={12}>
          <Icon name="back" />
        </Pressable>
        <Pressable accessibilityRole="button" disabled={!other} onPress={() => other && open({ at: 'person', name: other.username })} style={s.who}>
          {chat && <Avatar who={other ?? { name: chat.name }} size={36} />}
          <T look="strong" numberOfLines={1} style={{ flexShrink: 1 }}>
            {chat?.name ?? ' '}
          </T>
        </Pressable>
        {chat && !chat.direct && <Link label="Leave" onPress={leave} />}
      </View>
      {!!problem && (
        <View style={{ paddingHorizontal: 24, paddingVertical: 8 }}>
          <Problem>{problem}</Problem>
        </View>
      )}
      <FlatList
        style={{ flex: 1 }}
        inverted
        data={[...messages].reverse()}
        keyExtractor={(m) => String(m.id)}
        keyboardShouldPersistTaps="handled"
        contentContainerStyle={{ paddingHorizontal: 16, paddingVertical: 12 }}
        renderItem={({ item: m, index }) => {
          const before = messages[messages.length - 2 - index];
          const p = who.get(m.sender_id);
          const mine = p?.you === 'self';
          const fresh = !before || new Date(m.created_at).getTime() - new Date(before.created_at).getTime() > 3600e3;
          const today = day(m.created_at) === day(new Date().toISOString());
          return (
            <View>
              {fresh && (
                <T look="soft" style={s.when}>
                  {today ? time(m.created_at) : `${day(m.created_at)}, ${time(m.created_at)}`}
                </T>
              )}
              {!mine && chat && !chat.direct && (fresh || before.sender_id !== m.sender_id) && (
                <T look="soft" style={{ marginLeft: 12, marginTop: 8 }}>
                  {p?.name ?? 'Former member'}
                </T>
              )}
              <View style={[s.say, mine ? s.mine : s.theirs]}>
                <T selectable style={mine && { color: '#fff' }}>
                  {m.body || 'Sticker'}
                </T>
              </View>
            </View>
          );
        }}
      />
      {chat?.closed ? (
        <T look="soft" style={{ textAlign: 'center', padding: 16, paddingBottom: edge.bottom + 16 }}>
          You can’t write to each other any more.
        </T>
      ) : (
        <View style={[s.write, { paddingBottom: edge.bottom + 10 }]}>
          <TextInput accessibilityLabel="Message" placeholder="Message" placeholderTextColor={color.soft} value={text} onChangeText={setText} multiline maxLength={5000} style={s.input} />
          <RoundButton icon="send" label="Send" filled disabled={!text.trim() || sending} onPress={() => void send()} />
        </View>
      )}
    </KeyboardAvoidingView>
  );
}

const s = StyleSheet.create({
  top: { height: 56, paddingHorizontal: 16, flexDirection: 'row', alignItems: 'center', gap: 12, borderBottomWidth: 1, borderBottomColor: color.line },
  who: { flex: 1, flexDirection: 'row', alignItems: 'center', gap: 10 },
  when: { textAlign: 'center', marginVertical: 12 },
  say: { maxWidth: '80%', borderRadius: 20, paddingHorizontal: 14, paddingVertical: 9, marginVertical: 2 },
  mine: { alignSelf: 'flex-end', backgroundColor: color.blue },
  theirs: { alignSelf: 'flex-start', backgroundColor: '#eef0f2' },
  write: { flexDirection: 'row', alignItems: 'flex-end', gap: 10, paddingHorizontal: 16, paddingTop: 10, borderTopWidth: 1, borderTopColor: color.line },
  input: { flex: 1, maxHeight: 130, minHeight: 44, borderRadius: 22, backgroundColor: color.well, paddingHorizontal: 16, paddingTop: 11, paddingBottom: 11, fontFamily: 'Figtree-Regular', fontSize: 16, color: color.ink },
});
