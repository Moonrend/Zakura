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
        svgClassName="size-[110%]"
      />
    );
  }
  const bg = resolveBotColor(name, color);
  const eye = resolveBotEyeColor(bg);
  const normalizedShape = normalizeBotShape(shape);
  return (
    <Avatar aria-hidden="true" className={cn("after:hidden", className)}>
      <AvatarImage alt="" src={url} />
      <AvatarFallback
        style={{
          backgroundColor: bg,
          clipPath:
            normalizedShape === "hex"
              ? "polygon(50% 0,95% 24%,95% 76%,50% 100%,5% 76%,5% 24%)"
              : undefined,
        }}
      >
        <span
          className="absolute top-[23%] left-[52%] h-[16%] w-[7%] -rotate-[25deg] rounded-full"
          style={{ backgroundColor: eye }}
        />
        <span
          className="absolute top-[20%] left-[73%] h-[16%] w-[7%] -rotate-[25deg] rounded-full"
          style={{ backgroundColor: eye }}
        />
      </AvatarFallback>
    </Avatar>
  );
}
