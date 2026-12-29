import { tr } from "@/i18n";
import { Activity, ArchiveX, MessageSquareText } from "lucide-react";

export const trackingViews = [
  {
    path: "/messages",
    get label() {
      return tr("messages.messages");
    },
    icon: MessageSquareText,
  },
  {
    path: "/deliveries",
    get label() {
      return tr("messages.deliveries");
    },
    icon: Activity,
  },
  {
    path: "/dead-letters",
    get label() {
      return tr("messages.deadLetters");
    },
    icon: ArchiveX,
  },
] as const;
