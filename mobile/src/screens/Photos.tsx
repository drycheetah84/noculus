import * as ImagePicker from 'expo-image-picker';
import { useState } from 'react';
import { Alert, Linking, Pressable, Share, StyleSheet, View, useWindowDimensions } from 'react-native';
import { useAct, useApp, useLoad } from '../app';
import { Empty, Picture, RoundButton, Section } from '../bits';
import { explain } from '../explain';
import type { Photo } from '../types';
import { Busy, Button, Icon, Problem, Screen, T, color } from '../ui';
import { day, size } from '../words';

const isVideo = (f: Photo) => (f.mime_type || '').startsWith('video/');
const GAP = 3;

export function Photos() {
  const { server, open, say } = useApp();
  const { data, problem, reload } = useLoad<{ files: Photo[]; used: number; quota: number }>('/web/photos', 30_000);
  const [sending, setSending] = useState('');
  const { width } = useWindowDimensions();
  const across = width > 600 ? 5 : 3;
  const side = Math.floor((width - GAP * (across - 1)) / across);

  async function add() {
    try {
      const got = await ImagePicker.launchImageLibraryAsync({ mediaTypes: ['images', 'videos'], allowsMultipleSelection: true, quality: 1 });
      if (got.canceled) return;
      for (const [i, a] of got.assets.entries()) {
        const video = a.type === 'video';
        const name = a.fileName || `phone-${Date.now()}.${video ? 'mp4' : 'jpg'}`;
        const show = (part: number) => setSending(`Uploading ${i + 1} of ${got.assets.length}, ${Math.floor(part * 100)} %`);
        show(0);
        await server.addPhoto({ uri: a.uri, name, type: a.mimeType || (video ? 'video/mp4' : 'image/jpeg') }, show);
      }
      say('Uploaded');
    } catch (e) {
      say(explain(e));
    }
    setSending('');
    await reload();
  }

  const days = new Map<string, Photo[]>();
  for (const f of data?.files ?? []) {
    const d = day(f.created_at);
    days.set(d, [...(days.get(d) ?? []), f]);
  }
  return (
    <Screen title="Photos" onRefresh={reload} right={<RoundButton icon="plus" label="Upload" disabled={!!sending} onPress={() => void add()} />}>
      {data && data.files.length > 0 && <T look="soft">{`${size(data.used)}${data.quota > 0 ? ` of ${size(data.quota)}` : ''} used`}</T>}
      <Problem>{problem}</Problem>
      {!!sending && <Busy label={sending} />}
      {!data && !problem && <Busy label="Loading your photos" />}
      {data?.files.length === 0 && !sending && (
        <Empty title="No photos yet" action={<Button label="Upload from this phone" onPress={() => void add()} />}>
          Pictures and videos that your headset syncs show up here.
        </Empty>
      )}
      {[...days].map(([title, files]) => (
        <Section key={title} title={title}>
          <View style={{ marginHorizontal: -24, flexDirection: 'row', flexWrap: 'wrap', gap: GAP }}>
            {files.map((f) => (
              <Pressable key={f.id} accessibilityRole="button" accessibilityLabel={f.name || (isVideo(f) ? 'Video' : 'Picture')} onPress={() => open({ at: 'photo', photo: f })}>
                <Picture uri={f.thumbnail_url || (isVideo(f) ? null : f.url)} style={{ width: side, height: side }} instead={<View style={[s.blank, { width: side, height: side }]} />} />
                {isVideo(f) && (
                  <View style={s.play}>
                    <Icon name="play" size={18} tint="#fff" fill="#fff" />
                  </View>
                )}
              </Pressable>
            ))}
          </View>
        </Section>
      ))}
    </Screen>
  );
}

export function PhotoPage({ photo: f }: { photo: Photo }) {
  const { server, back, say } = useApp();
  const { busy, act } = useAct();
  const { width, height } = useWindowDimensions();
  const wide = width;
  const tall = Math.min(height * 0.6, f.width && f.height ? (wide * f.height) / f.width : wide);
  const link = async () => (await server.call('POST', '/web/photos/share', { ids: [f.id] })).url as string;
  return (
    <Screen title={f.name || day(f.created_at)} bare onBack={back}>
      <View style={{ marginHorizontal: -24, backgroundColor: '#000' }}>
        {isVideo(f) ? (
          <Pressable accessibilityRole="button" accessibilityLabel="Play" onPress={() => f.url && void Linking.openURL(f.url)}>
            <Picture uri={f.thumbnail_url} style={{ width: wide, height: tall }} instead={<View style={{ width: wide, height: tall }} />} fit="contain" />
            <View style={s.big}>
              <Icon name="play" size={32} tint="#fff" fill="#fff" />
            </View>
          </Pressable>
        ) : (
          <Picture uri={f.url} label={f.name || 'Picture'} style={{ width: wide, height: tall, backgroundColor: '#000' }} fit="contain" instead={<View style={{ width: wide, height: tall }} />} />
        )}
      </View>
      <View>
        <T look="strong">{f.name || day(f.created_at)}</T>
        <T look="soft">{[day(f.created_at), f.width && `${f.width} × ${f.height}`, size(f.size)].filter(Boolean).join(' • ')}</T>
      </View>
      <View style={{ gap: 10 }}>
        <Button label="Share a link" busy={busy === 'share'} onPress={() => void act('share', async () => void (await Share.share({ message: await link() })))} />
        <T look="soft">Everybody with the link can see it for 30 days.</T>
        <Button label="Open in the browser to save it" quiet onPress={() => f.url && void Linking.openURL(f.url)} />
        {!isVideo(f) && <Button label="Use as profile picture" quiet busy={busy === 'face'} onPress={() => void act('face', async () => (await server.call('PATCH', '/web/settings', { photo: f.id }), say('That’s your profile picture now')))} />}
        <Button
          label="Delete"
          quiet
          busy={busy === 'delete'}
          onPress={() =>
            Alert.alert('Delete this file?', 'It’s deleted from this server. Copies in your headset stay.', [
              { text: 'Cancel', style: 'cancel' },
              { text: 'Delete', style: 'destructive', onPress: () => void act('delete', async () => (await server.call('DELETE', `/api/v1/me/media/${f.id}`), say('Deleted'), back())) },
            ])
          }
        />
      </View>
    </Screen>
  );
}

const s = StyleSheet.create({
  blank: { backgroundColor: '#dfe3e8' },
  play: { position: 'absolute', right: 6, bottom: 6 },
  big: { position: 'absolute', left: 0, right: 0, top: 0, bottom: 0, alignItems: 'center', justifyContent: 'center', backgroundColor: 'rgba(0,0,0,0.25)' },
});
