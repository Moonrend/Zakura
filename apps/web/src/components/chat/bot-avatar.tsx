"use client";

import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import {
  BOT_COLORS,
  BOT_COLOR_PRESETS,
  BOT_SHAPE_PRESETS,
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
} from "@/lib/bot-appearance";
import { cn } from "@/lib/utils";
import { AgentCharacter } from "./agent-character";

export {
  BOT_COLORS,
  BOT_COLOR_PRESETS,
  BOT_SHAPE_PRESETS,
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
};

export function BotAvatar({
  name,
  url,
  color,
  shape,
  className,
}: {
  name: string;
  url?: string | null;
  color?: string | null;
  shape?: string | null;
  className?: string;
}) {
  if (!url) {
    return (
      <AgentCharacter
        mood="idle"
        staticFrame
        ariaHidden
        name={name}
        color={color}
        shape={shape}
        className={cn("size-8 overflow-visible", className)}
        svgClassName="size-[108%]"
      />
    );
  }
  return (
    <Avatar
      aria-hidden="true"
      className={cn("overflow-visible after:hidden", className)}
    >
      <AvatarImage alt="" src={url} />
      <AvatarFallback className="overflow-visible bg-transparent p-0">
        <AgentCharacter
          mood="idle"
          staticFrame
          ariaHidden
          name={name}
          color={color}
          shape={shape}
          className="size-full overflow-visible"
          svgClassName="size-[108%]"
        />
      </AvatarFallback>
    </Avatar>
  );
}
