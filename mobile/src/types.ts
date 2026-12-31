// What the server answers with.
export interface AppCard {
  id: string;
  name: string;
  developer: string;
  category: string;
  short: string;
  icon: string;
  hero: string;
  version: string;
  state: 'owned' | 'get' | 'soon' | 'ask' | 'test';
  early_access: boolean;
  added: string;
  installable: boolean;
  ratings?: number;
  rating?: number;
}
export interface Review {
  score: number;
  title: string;
  text: string;
  by: string;
  date: string;
  reply?: string;
}
export interface AppFull extends AppCard {
  description: string;
  package: string;
  updated: string;
  size?: number;
  screenshots?: string[];
  channel: string;
  channels: string[];
  asked?: boolean;
  reviews: Review[];
  my_review?: { score: number; title: string; text: string };
}
export interface HeadsetInfo {
  id: string;
  model: string;
  serial_end: string;
  last_seen: string;
  operations: { app: string; operation: string; status: string; at: string }[];
}
export interface Person {
  id: string;
  username: string;
  name: string;
  photo: string;
  you: '' | 'self' | 'friends' | 'following' | 'requested' | 'blocked';
  follows_you: boolean;
  private: boolean;
  online: boolean;
  activity: string;
}
export interface People {
  friends: Person[];
  following: Person[];
  followers: Person[];
  requests: Person[];
  requested: Person[];
  blocked: Person[];
  suggested: Person[];
}
export interface Profile extends Person {
  joined: string;
  biography?: string;
  followers?: number;
  following?: number;
  apps: { id: string; name: string; icon: string }[];
}
export interface Party {
  id: string;
  chat: string;
  open: boolean;
  leads: boolean;
  people: Person[];
  invited: Person[];
  by?: Person;
}
export interface Chat {
  id: string;
  name: string;
  picture: string;
  direct: boolean;
  people: Person[];
}
export interface ChatLine extends Chat {
  last: string;
  mine: boolean;
  at: string;
  unread: boolean;
}
export interface Message {
  id: number;
  sender_id: string;
  body: string;
  created_at: string;
}
export interface Photo {
  id: string;
  name: string;
  mime_type: string;
  size: number;
  width?: number;
  height?: number;
  created_at: string;
  url: string | null;
  thumbnail_url: string | null;
}
export interface News {
  notifications: { id: string; title: string; text: string; at: string; new: boolean; link: string }[];
  new: number;
  tests: { app: { id: string; name: string; icon: string; developer: string }; channel: string; at: string }[];
  unread_chats: number;
  follow_requests: number;
}
export interface Settings {
  name: string;
  username: string;
  email: string;
  photo: string;
  biography: string;
  privacy: Record<string, string>;
  choices: { key: string; name: string; about: string; values: string[] }[];
}
