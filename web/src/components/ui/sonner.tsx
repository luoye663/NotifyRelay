import { Toaster as Sonner, type ToasterProps } from "sonner";
import { useTheme } from "@/contexts/theme";

export function Toaster(props: ToasterProps) {
  const { resolvedTheme } = useTheme();
  return (
    <Sonner
      theme={resolvedTheme}
      position="bottom-right"
      closeButton
      richColors
      toastOptions={{
        classNames: {
          toast:
            "font-sans text-sm border border-border shadow-lg rounded-lg bg-card text-foreground",
          title: "font-medium",
          description: "text-xs text-muted-foreground",
        },
      }}
      {...props}
    />
  );
}
