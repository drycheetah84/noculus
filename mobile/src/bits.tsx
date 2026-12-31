// Pieces that several pages share.
import { useState, type ReactNode } from 'react';
import { Image, Pressable, ScrollView, StyleSheet, View } from 'react-native';
import type { AppCard, Person } from './types';
import { Icon, T, color } from './ui';
import { label } from './words';

const web = (u?: string | null): u is string => !!u && /^https?:\/\//i.test(u);

/** A picture from the server, or what stands in for it while there is none. */
export function Picture(p: { uri?: string | null; style: object; label?: string; instead?: ReactNode; fit?: 'cover' | 'contain' }) {
  const [broken, setBroken] = useState('');
  if (!web(p.uri) || broken === p.uri) return <>{p.instead}</>;
  const uri = p.uri;
  return <Image source={{ uri }} resizeMode={p.fit ?? 'cover'} accessible={!!p.label} accessibilityLabel={p.label} onError={() => setBroken(uri)} style={[{ backgroundColor: color.well }, p.style]} />;
}

function Letter({ name, box, size }: { name: string; box: object; size: number }) {
  return (
    <View style={[box, s.letter]} importantForAccessibility="no-hide-descendants" accessibilityElementsHidden>
      <T look="strong" style={{ fontSize: size * 0.42, lineHeight: size * 0.55, color: color.blue }}>
        {[...(name || '?')][0].toUpperCase()}
      </T>
    </View>
  );
}

export function AppIcon({ app, size = 56 }: { app: { name: string; icon: string }; size?: number }) {
  const box = { width: size, height: size, borderRadius: size * 0.22 };
  return <Picture uri={app.icon} style={box} instead={<Letter name={app.name} box={box} size={size} />} />;
}

export function Avatar({ who, size = 44 }: { who: { name: string; photo?: string; online?: boolean }; size?: number }) {
  const box = { width: size, height: size, borderRadius: size / 2 };
  return (
    <View>
      <Picture uri={who.photo} style={box} instead={<Letter name={who.name} box={box} size={size} />} />
      {who.online && <View style={s.online} accessibilityLabel="Online" />}
    </View>
  );
}

export const STATES = { owned: 'In your library', get: 'Free', soon: 'Coming soon', ask: 'On request', test: 'Open for testing' };
export const about = (a: AppCard) => [label(a.category), a.developer].filter(Boolean).join(' • ');

export function Stars({ n, size = 16, onPick }: { n: number; size?: number; onPick?: (n: number) => void }) {
  return (
    <View style={{ flexDirection: 'row', gap: size / 6 }} accessible={!onPick} accessibilityLabel={onPick ? undefined : `${n.toFixed(1)} out of 5 stars`}>
      {[1, 2, 3, 4, 5].map((i) => {
        const on = n >= i - 0.5;
        const star = <Icon name="star" size={size} tint={on ? color.bar : '#ced3d9'} fill={on ? color.bar : 'none'} />;
        return onPick ? (
          <Pressable key={i} accessibilityRole="button" accessibilityLabel={i === 1 ? '1 star' : `${i} stars`} accessibilityState={{ selected: n === i }} onPress={() => onPick(i)} hitSlop={4}>
            {star}
          </Pressable>
        ) : (
          <View key={i}>{star}</View>
        );
      })}
    </View>
  );
}

/** Choices in a row, one of them on. */
export function Pills<K extends string>({ of, on, onPick }: { of: [K, string][]; on: K; onPick: (k: K) => void }) {
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} style={s.bleed} contentContainerStyle={{ gap: 8, paddingHorizontal: 24 }} keyboardShouldPersistTaps="handled">
      {of.map(([k, name]) => (
        <Pressable key={k} accessibilityRole="button" accessibilityState={{ selected: k === on }} onPress={() => onPick(k)} style={[s.pill, k === on && { backgroundColor: color.ink, borderColor: color.ink }]}>
          <T look="strong" style={{ fontSize: 14, lineHeight: 18, color: k === on ? '#fff' : color.ink }}>
            {name}
          </T>
        </Pressable>
      ))}
    </ScrollView>
  );
}

export function Empty({ title, children, action }: { title: string; children: string; action?: ReactNode }) {
  return (
    <View style={{ gap: 12, paddingVertical: 24 }}>
      <T look="head">{title}</T>
      <T look="soft">{children}</T>
      {action}
    </View>
  );
}

export function Section({ title, right, children }: { title: string; right?: ReactNode; children: ReactNode }) {
  return (
    <View style={{ gap: 12, marginTop: 4 }}>
      <View style={{ flexDirection: 'row', justifyContent: 'space-between', alignItems: 'center' }}>
        <T look="head">{title}</T>
        {right}
      </View>
      {children}
    </View>
  );
}

/** A list whose lines reach the edges of the screen. */
export const Lines = ({ children }: { children: ReactNode }) => <View style={s.lines}>{children}</View>;

export const Dot = () => <View style={s.dot} accessibilityLabel="New" />;

export function RoundButton(p: { icon: Parameters<typeof Icon>[0]['name']; label: string; onPress: () => void; dot?: boolean; filled?: boolean; disabled?: boolean }) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={p.label}
      accessibilityState={{ disabled: p.disabled }}
      disabled={p.disabled}
      onPress={p.onPress}
      hitSlop={6}
      style={({ pressed }) => [s.round, p.filled && { backgroundColor: p.disabled ? '#ced3d9' : color.blue }, pressed && { opacity: 0.6 }]}
    >
      <Icon name={p.icon} size={22} tint={p.filled ? '#fff' : color.ink} />
      {p.dot && <View style={[s.dot, { position: 'absolute', top: 6, right: 6 }]} />}
    </Pressable>
  );
}

export const standing = (p: Person) => `@${p.username}${p.online ? ` • ${p.activity || 'Online'}` : ''}`;

const s = StyleSheet.create({
  letter: { backgroundColor: '#e6efff', alignItems: 'center', justifyContent: 'center' },
  online: { position: 'absolute', right: -1, bottom: -1, width: 13, height: 13, borderRadius: 7, backgroundColor: '#2aa845', borderWidth: 2, borderColor: '#fff' },
  bleed: { marginHorizontal: -24, flexGrow: 0 },
  pill: { borderWidth: 1, borderColor: '#ced3d9', borderRadius: 100, paddingHorizontal: 14, paddingVertical: 8 },
  lines: { borderTopWidth: 1, borderTopColor: color.line, marginHorizontal: -24, paddingHorizontal: 24 },
  dot: { width: 10, height: 10, borderRadius: 5, backgroundColor: color.bar },
  round: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center', backgroundColor: color.well },
});
