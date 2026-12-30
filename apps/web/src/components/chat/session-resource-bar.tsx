"use client";

import { AnimatePresence, motion } from "motion/react";
import { spring } from "@/lib/springs";
import {
  useSessionResources,
  type UseSessionResourcesOptions,
} from "@/hooks/use-session-resources";
import { SessionResourceNotice } from "./session-resource-notice";

/**
 * The computer/model notice of one conversation. Mount it keyed by agent and
 * session: a new conversation then starts from its own cached answer in its
 * first frame and never shows the previous conversation's notice while its
 * own check is in flight.
 *
 * Appearing later (a fresh problem) it opens on spring.fast; the transcript
 * above follows the shrinking viewport through useStickToBottom, so its
 * bottom stays put.
 */
export function SessionResourceBar(props: UseSessionResourcesOptions) {
  const resources = useSessionResources(props);
  return (
    <AnimatePresence initial={false}>
      {resources.notice ? (
        <motion.div
          key="session-resource-notice"
          className="overflow-hidden"
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: "auto", opacity: 1 }}
          exit={{ height: 0, opacity: 0, transition: spring.fast.exit }}
          transition={spring.fast}
        >
          <SessionResourceNotice resources={resources} />
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}
