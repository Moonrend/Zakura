"use client";

import { createContext, useContext } from "react";

type SpaceSettingsValue = {
  spaceId: string;
};

const SpaceSettingsContext = createContext<SpaceSettingsValue | null>(null);

export function useSpaceSettings(): SpaceSettingsValue {
  const value = useContext(SpaceSettingsContext);
  if (!value) {
    throw new Error("useSpaceSettings must be used within SpaceSettingsLayout");
  }
  return value;
}

export default function SpaceSettingsLayout({
  children,
  spaceId,
}: {
  children: React.ReactNode;
  spaceId: string;
}) {
  return (
    <SpaceSettingsContext.Provider value={{ spaceId }}>
      {children}
    </SpaceSettingsContext.Provider>
  );
}
