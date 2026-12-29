import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

interface Row {
  id: number;
  key: string;
  value: string;
}

export function KeyValueEditor({
  id,
  value,
  onChange,
  keyPlaceholder = "Header-Name",
  valuePlaceholder = tr("common.value"),
}: {
  id?: string;
  value: Record<string, string>;
  onChange: (next: Record<string, string>) => void;
  keyPlaceholder?: string;
  valuePlaceholder?: string;
}) {
  useLocale();
  const nextIdRef = React.useRef(1);
  const [rows, setRows] = React.useState<Row[]>(() =>
    Object.entries(value).map(([k, v]) => ({
      id: nextIdRef.current++,
      key: k,
      value: v,
    })),
  );

  React.useEffect(() => {
    const current = Object.fromEntries(
      rows.filter((row) => row.key.trim()).map((row) => [row.key, row.value]),
    );
    if (JSON.stringify(current) === JSON.stringify(value)) return;
    setRows(
      Object.entries(value).map(([k, v]) => ({
        id: nextIdRef.current++,
        key: k,
        value: v,
      })),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);

  const duplicateKeys = React.useMemo(() => {
    const seen = new Set<string>();
    const dups = new Set<string>();
    for (const row of rows) {
      const k = row.key.trim();
      if (!k) continue;
      if (seen.has(k)) dups.add(k);
      seen.add(k);
    }
    return dups;
  }, [rows]);

  const emitRows = (nextRows: Row[]) => {
    setRows(nextRows);
    const seen = new Set<string>();
    let hasDup = false;
    for (const row of nextRows) {
      const k = row.key.trim();
      if (!k) continue;
      if (seen.has(k)) hasDup = true;
      seen.add(k);
    }
    if (hasDup) return;
    onChange(
      Object.fromEntries(
        nextRows
          .filter((row) => row.key.trim())
          .map((row) => [row.key, row.value]),
      ),
    );
  };

  return (
    <div id={id} role="group" className="space-y-2">
      {rows.map((row, index) => (
        <div
          key={row.id}
          className="grid grid-cols-[1fr_1fr_auto] items-center gap-2"
        >
          <Input
            value={row.key}
            aria-label={tr("common.rowKey", { value1: index + 1 })}
            aria-invalid={duplicateKeys.has(row.key.trim())}
            placeholder={keyPlaceholder}
            className="font-mono text-xs"
            onChange={(e) => {
              const nextRows = rows.map((item) =>
                item.id === row.id ? { ...item, key: e.target.value } : item,
              );
              emitRows(nextRows);
            }}
          />
          <Input
            value={row.value}
            aria-label={tr("common.rowValue", { value1: index + 1 })}
            placeholder={valuePlaceholder}
            className="font-mono text-xs"
            onChange={(e) => {
              const nextRows = rows.map((item) =>
                item.id === row.id ? { ...item, value: e.target.value } : item,
              );
              emitRows(nextRows);
            }}
          />
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={tr("common.deleteKeyValuePairInRow", {
              value1: index + 1,
            })}
            onClick={() => emitRows(rows.filter((item) => item.id !== row.id))}
          >
            <Trash2 className="size-3.5" />
          </Button>
        </div>
      ))}
      {duplicateKeys.size > 0 && (
        <p role="alert" className="text-xs text-rose-600 dark:text-rose-400">
          {tr("common.duplicateKey")}
          {Array.from(duplicateKeys).join(tr("common.listSeparator"))}
        </p>
      )}
      <Button
        type="button"
        variant="outline"
        size="sm"
        onClick={() =>
          setRows((prev) => [
            ...prev,
            { id: nextIdRef.current++, key: "", value: "" },
          ])
        }
      >
        <Plus className="size-3.5" />
        {tr("common.addKeyValuePair")}
      </Button>
    </div>
  );
}
