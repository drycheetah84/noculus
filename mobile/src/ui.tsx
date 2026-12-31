import type { ReactNode } from 'react';
import { useState } from 'react';
import {
  ActivityIndicator,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  RefreshControl,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
  type TextInputProps,
  type TextProps,
} from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import Svg, { Path } from 'react-native-svg';

export const color = {
  ink: '#111112',
  soft: '#686a6e',
  line: '#dee3e9',
  edge: '#8f959c',
  well: '#f5f6f7',
  blue: '#0040dc',
  bar: '#0064e0',
  green: '#147b29',
  bad: '#c80a28',
};
const font = { regular: 'Figtree-Regular', medium: 'Figtree-Medium', bold: 'Figtree-SemiBold' };

const PATHS = {
  back: 'M15 5l-7 7 7 7',
  next: 'M9 5l7 7-7 7',
  check: 'M5 12.5l4.5 4.5L19 7.5',
  cross: 'M6 6l12 12M18 6L6 18',
  lock: 'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 017 0v3',
  store: 'M4 9h16l-1 11H5zM8.5 9V7.5a3.5 3.5 0 017 0V9',
  headset: 'M4 8h16a1.5 1.5 0 011.5 1.5v6A1.5 1.5 0 0120 17h-4l-2.5-2.5h-3L8 17H4a1.5 1.5 0 01-1.5-1.5v-6A1.5 1.5 0 014 8z',
  chat: 'M21 16a2 2 0 01-2 2H8l-5 4V5a2 2 0 012-2h14a2 2 0 012 2z',
  photo: 'M5 4h14a1.5 1.5 0 011.5 1.5v13A1.5 1.5 0 0119 20H5a1.5 1.5 0 01-1.5-1.5v-13A1.5 1.5 0 015 4zM4 17l5-5 4 4 2.5-2.5L20 18M15.5 8.5h.01',
  user: 'M19 21v-2a4 4 0 00-4-4H9a4 4 0 00-4 4v2M8 7a4 4 0 108 0 4 4 0 10-8 0',
  bell: 'M10.3 21a2 2 0 003.4 0M4 17h16c-1.5-2-2-4-2-9A6 6 0 006 8c0 5-.5 7-2 9z',
  send: 'M12 19V5M5 12l7-7 7 7',
  plus: 'M5 12h14M12 5v14',
  play: 'M7 4v16l13-8z',
  star: 'M12 2.5l2.9 6 6.6.9-4.8 4.6 1.2 6.5L12 17.4l-5.9 3.1 1.2-6.5L2.5 9.4l6.6-.9z',
  eye: 'M3 8c4.5 6 13.5 6 18 0M6.5 12.2L4.5 15.5M12 13v4.2M17.5 12.2l2 3.3',
};
const WIFI = ['M12 19h.01', 'M8.5 15.5a5 5 0 017 0', 'M5.5 12.3a9.3 9.3 0 0113 0', 'M2.5 9a13.5 13.5 0 0119 0'];

export type IconName = keyof typeof PATHS;
export function Icon({ name, size = 24, tint = color.ink, fill = 'none' }: { name: IconName; size?: number; tint?: string; fill?: string }) {
  return (
    <Svg width={size} height={size} viewBox="0 0 24 24" fill={fill} stroke={tint} strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
      <Path d={PATHS[name]} />
    </Svg>
  );
}

/** Level 0 to 4, as Android counts them. */
export function WifiIcon({ level }: { level: number }) {
  return (
    <Svg width={24} height={24} viewBox="0 0 24 24" fill="none" strokeWidth={2} strokeLinecap="round">
      {WIFI.map((d, i) => (
        <Path key={d} d={d} stroke={i === 0 || i < level ? color.ink : '#ced3d9'} />
      ))}
    </Svg>
  );
}

type Look = 'title' | 'head' | 'body' | 'strong' | 'soft' | 'bad';
export function T({ look = 'body', style, ...rest }: TextProps & { look?: Look }) {
  const heading = look === 'title' || look === 'head';
  return <Text accessibilityRole={heading ? 'header' : undefined} style={[s.text, s[look], style]} {...rest} />;
}

export function Button(p: { label: string; onPress: () => void; quiet?: boolean; small?: boolean; disabled?: boolean; busy?: boolean }) {
  const off = p.disabled || p.busy;
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityState={{ disabled: off, busy: p.busy }}
      disabled={off}
      onPress={p.onPress}
      style={({ pressed }) => [s.button, p.small && s.small, p.quiet && s.quiet, pressed && { opacity: 0.7 }, off && s.off]}
    >
      {p.busy && <ActivityIndicator size="small" color={color.soft} />}
      <Text style={[s.label, p.quiet && { color: color.blue }, off && { color: color.soft }]}>{p.label}</Text>
    </Pressable>
  );
}

export function Link({ label, onPress }: { label: string; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="button" onPress={onPress} hitSlop={8} style={({ pressed }) => [s.link, pressed && { opacity: 0.6 }]}>
      <Text style={[s.label, { color: color.blue }]}>{label}</Text>
    </Pressable>
  );
}

export function Field({ label, hint, ...input }: TextInputProps & { label: string; hint?: string }) {
  const [focused, setFocused] = useState(false);
  return (
    <View style={{ gap: 6 }}>
      <T look="strong">{label}</T>
      <TextInput
        accessibilityLabel={label}
        autoCorrect={false}
        autoCapitalize="none"
        placeholderTextColor={color.soft}
        {...input}
        onFocus={() => setFocused(true)}
        onBlur={() => setFocused(false)}
        style={[s.input, input.multiline && s.tall, focused && s.focused]}
      />
      {hint && <T look="soft">{hint}</T>}
    </View>
  );
}

export function Problem({ children }: { children: ReactNode }) {
  return children ? (
    <T look="bad" accessibilityRole="alert" accessibilityLiveRegion="polite">
      {children}
    </T>
  ) : null;
}

export function Busy({ label }: { label: string }) {
  return (
    <View style={s.busy}>
      <ActivityIndicator color={color.bar} />
      <T look="soft" accessibilityLiveRegion="polite" style={{ flexShrink: 1 }}>
        {label}
      </T>
    </View>
  );
}

export function Row(p: { title: string; note?: string; left?: ReactNode; right?: ReactNode; onPress?: () => void; bad?: boolean }) {
  const inside = (
    <>
      {p.left}
      <View style={{ flex: 1 }}>
        <T look="strong">{p.title}</T>
        {!!p.note && <T look={p.bad ? 'bad' : 'soft'}>{p.note}</T>}
      </View>
      {p.right ?? (p.onPress && <Icon name="next" size={20} tint={color.soft} />)}
    </>
  );
  if (!p.onPress) return <View style={s.row}>{inside}</View>;
  return (
    <Pressable accessibilityRole="button" onPress={p.onPress} style={({ pressed }) => [s.row, pressed && { backgroundColor: color.well }]}>
      {inside}
    </Pressable>
  );
}

export function Screen(p: {
  title: string;
  /** Leaves out the large title, for pages that show it themselves. */
  bare?: boolean;
  onBack?: () => void;
  right?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  onRefresh?: () => Promise<unknown>;
}) {
  const [pulling, setPulling] = useState(false);
  const edge = useSafeAreaInsets();
  return (
    <KeyboardAvoidingView behavior={Platform.OS === 'ios' ? 'padding' : 'height'} style={[s.screen, { paddingTop: edge.top }]}>
      <View style={s.bar}>
        {p.onBack ? (
          <Pressable accessibilityRole="button" accessibilityLabel="Back" onPress={p.onBack} hitSlop={12} style={s.back}>
            <Icon name="back" />
          </Pressable>
        ) : (
          <View style={s.brand}>
            <Icon name="eye" size={28} tint={color.bar} />
            <T look="strong" style={{ fontSize: 18 }}>
              Noculus
            </T>
          </View>
        )}
        {p.right}
      </View>
      <ScrollView
        keyboardShouldPersistTaps="handled"
        refreshControl={
          p.onRefresh && (
            <RefreshControl
              refreshing={pulling}
              tintColor={color.bar}
              colors={[color.bar]}
              onRefresh={() => {
                setPulling(true);
                void p.onRefresh!().finally(() => setPulling(false));
              }}
            />
          )
        }
        contentContainerStyle={[s.content, { paddingBottom: p.footer ? 24 : edge.bottom + 24 }]}>
        {!p.bare && <T look="title">{p.title}</T>}
        {p.children}
      </ScrollView>
      {p.footer && <View style={[s.footer, { paddingBottom: edge.bottom + 16 }]}>{p.footer}</View>}
    </KeyboardAvoidingView>
  );
}

const s = StyleSheet.create({
  text: { fontFamily: font.regular, fontSize: 16, lineHeight: 22, color: color.ink },
  title: { fontFamily: font.medium, fontSize: 26, lineHeight: 33 },
  head: { fontFamily: font.medium, fontSize: 20, lineHeight: 26 },
  body: {},
  strong: { fontFamily: font.bold },
  soft: { color: color.soft, fontSize: 15, lineHeight: 20 },
  bad: { color: color.bad, fontSize: 15, lineHeight: 20 },
  button: {
    minHeight: 48,
    borderRadius: 100,
    paddingHorizontal: 24,
    paddingVertical: 12,
    flexDirection: 'row',
    gap: 10,
    alignItems: 'center',
    justifyContent: 'center',
    backgroundColor: color.blue,
    borderWidth: 1,
    borderColor: 'transparent',
  },
  quiet: { backgroundColor: '#fff', borderColor: '#ced3d9' },
  small: { minHeight: 40, paddingHorizontal: 16, paddingVertical: 8 },
  off: { backgroundColor: '#e4e6e9', borderColor: 'transparent' },
  label: { fontFamily: font.bold, fontSize: 16, lineHeight: 22, color: '#fff', textAlign: 'center' },
  link: { alignSelf: 'center', paddingVertical: 8 },
  input: {
    height: 52,
    borderWidth: 1,
    borderColor: color.edge,
    borderRadius: 8,
    paddingHorizontal: 16,
    fontFamily: font.regular,
    fontSize: 16,
    color: color.ink,
    backgroundColor: '#fff',
  },
  tall: { height: undefined, minHeight: 104, paddingTop: 14, paddingBottom: 14, textAlignVertical: 'top' },
  focused: { borderColor: color.bar, ...(Platform.OS === 'web' ? { outlineColor: color.bar, outlineWidth: 1 } : {}) },
  busy: { flexDirection: 'row', gap: 12, alignItems: 'center' },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 16,
    minHeight: 64,
    paddingVertical: 12,
    marginHorizontal: -24,
    paddingHorizontal: 24,
    borderBottomWidth: 1,
    borderBottomColor: color.line,
  },
  screen: { flex: 1, backgroundColor: '#fff' },
  // The bar above the content
  bar: { height: 56, paddingHorizontal: 24, flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  back: { width: 32, marginLeft: -6 },
  brand: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  content: { flexGrow: 1, paddingHorizontal: 24, paddingTop: 8, gap: 20 },
  footer: { paddingHorizontal: 24, paddingTop: 12, gap: 8, backgroundColor: '#fff' },
});
