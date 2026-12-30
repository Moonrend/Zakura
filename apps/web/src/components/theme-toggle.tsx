"use client";

import { useTheme } from "next-themes";
import { useEffect, useState } from "react";
import { Monitor, Moon, Sun } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Tooltip } from "@/components/ui/tooltip";

const THEMES = [
  { value: "light", label: "浅色", icon: Sun },
  { value: "dark", label: "深色", icon: Moon },
  { value: "system", label: "跟随系统", icon: Monitor },
] as const;

export function ThemeToggle() {
  const { theme, setTheme } = useTheme();
  const [mounted, setMounted] = useState(false);
  const [open, setOpen] = useState(false);

  useEffect(() => setMounted(true), []);

  const current = mounted ? THEMES.findIndex((item) => item.value === (theme ?? "system")) : 2;
  const Icon = THEMES[current < 0 ? 2 : current].icon;

  return (
    <DropdownMenu size="compact" open={open} onOpenChange={setOpen}>
      {/* Closed while the menu is open, or the bubble reopens over it. */}
      <Tooltip content="主题" forceOpen={open ? false : undefined}>
        <DropdownTrigger
          disabled={!mounted}
          render={
            <Button variant="ghost" size="icon-compact" aria-label="主题">
              <Icon />
            </Button>
          }
        />
      </Tooltip>
      <DropdownContent align="end" checkedIndex={current < 0 ? undefined : current}>
        {THEMES.map((item, index) => (
          <MenuItem
            key={item.value}
            index={index}
            icon={item.icon}
            label={item.label}
            checked={index === current}
            onSelect={() => setTheme(item.value)}
          />
        ))}
      </DropdownContent>
    </DropdownMenu>
  );
}
