"use client";

import type { ReactNode } from "react";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";

/** Options most people leave alone, folded under 高级. */
export function AdvancedFields({ children, defaultOpen = false }: { children: ReactNode; defaultOpen?: boolean }) {
  return (
    <Accordion type="single" collapsible defaultValue={defaultOpen ? "advanced" : undefined} className="-mx-3">
      <AccordionItem value="advanced" highlight="trigger">
        <AccordionTrigger>高级</AccordionTrigger>
        <AccordionContent>
          <div className="flex flex-col gap-4 pt-2 text-foreground">{children}</div>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}
