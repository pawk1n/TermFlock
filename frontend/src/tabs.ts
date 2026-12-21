import type { Profile } from './library';

export type TabState = {
  title: string;
  status: 'idle' | 'connecting' | 'active';
  pending: boolean;
  error: boolean;
  lost: boolean;
  transferring: boolean;
  empty: boolean;
  profileId: number;
  address: string;
};

export type Tab = TabState & { id: number; initial?: Profile };
