import * as React from "react";
import type { FormField, FormSchema } from "@/api/providers";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { KeyValueEditor } from "@/components/shared/key-value-editor";
import { SecretInput } from "@/components/shared/secret-input";
import { cn } from "@/lib/utils";

export interface DynamicFormHandle {
  validate: () => boolean;
}

interface DynamicFormProps {
  schema: FormSchema;
  value: Record<string, unknown>;
  onChange: (next: Record<string, unknown>) => void;
  errors?: Record<string, string>;
  setSecrets?: Record<string, boolean>;
  clearSecretKeys?: string[];
  onToggleSecretClear?: (key: string, clear: boolean) => void;
}

const WIDE_FIELD_TYPES = new Set([
  "textarea",
  "template",
  "json",
  "key_value",
  "multi_select",
]);

export const DynamicForm = React.forwardRef<DynamicFormHandle, DynamicFormProps>(
  function DynamicForm(
    {
      schema,
      value,
      onChange,
      errors = {},
      setSecrets = {},
      clearSecretKeys = [],
      onToggleSecretClear,
    },
    ref,
  ) {
    const formId = React.useId();
    const [localErrors, setLocalErrors] = React.useState<
      Record<string, string>
    >({});

    React.useEffect(() => {
      let changed = false;
      const next = { ...value };
      for (const section of schema.sections) {
        for (const field of section.fields) {
          if (!(field.key in next) && field.default !== undefined) {
            next[field.key] = JSON.parse(
              JSON.stringify(field.default),
            ) as unknown;
            changed = true;
          }
        }
      }
      if (changed) onChange(next);
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [schema]);

    const isVisible = React.useCallback(
      (field: FormField) => {
        const rule = field.visible_when;
        if (!rule) return true;
        const actual = value[rule.field];
        if (rule.op === "equals") return actual === rule.value;
        if (rule.op === "not_equals") return actual !== rule.value;
        return Array.isArray(rule.value) && rule.value.includes(actual);
      },
      [value],
    );

    const validate = React.useCallback(() => {
      const nextErrors: Record<string, string> = {};
      for (const section of schema.sections) {
        for (const field of section.fields) {
          if (!isVisible(field)) continue;
          const fieldVal = value[field.key];
          const empty =
            fieldVal === undefined || fieldVal === null || fieldVal === "";
          const keptSecret =
            field.secret &&
            setSecrets[field.key] &&
            !clearSecretKeys.includes(field.key);
          if (field.required && empty && !keptSecret) {
            nextErrors[field.key] = "此字段为必填项";
            continue;
          }
          if (empty) continue;
          if (field.type === "json") {
            try {
              JSON.parse(String(fieldVal));
            } catch {
              nextErrors[field.key] = "JSON 不合法";
            }
          }
          if (field.type === "url") {
            try {
              const parsed = new URL(String(fieldVal));
              if (
                field.validation?.allowed_schemes?.length &&
                !field.validation.allowed_schemes.includes(
                  parsed.protocol.slice(0, -1),
                )
              ) {
                nextErrors[field.key] = "URL 协议不受支持";
              }
            } catch {
              nextErrors[field.key] = "URL 不合法";
            }
          }
          if (field.type === "number") {
            const num = Number(fieldVal);
            if (
              field.validation?.min !== undefined &&
              num < field.validation.min
            ) {
              nextErrors[field.key] = `不能小于 ${field.validation.min}`;
            }
            if (
              field.validation?.max !== undefined &&
              num > field.validation.max
            ) {
              nextErrors[field.key] = `不能大于 ${field.validation.max}`;
            }
          }
        }
      }
      setLocalErrors(nextErrors);
      return Object.keys(nextErrors).length === 0;
    }, [schema, value, isVisible, setSecrets, clearSecretKeys]);

    React.useImperativeHandle(ref, () => ({ validate }), [validate]);

    const setValue = (key: string, nextVal: unknown) => {
      setLocalErrors((prev) => {
        if (!(key in prev)) return prev;
        const copy = { ...prev };
        delete copy[key];
        return copy;
      });
      onChange({ ...value, [key]: nextVal });
    };

    const stringValues = (key: string) => {
      const val = value[key];
      return Array.isArray(val) ? val.map(String) : [];
    };

    const keyValues = (key: string) => {
      const val = value[key];
      return val && typeof val === "object" && !Array.isArray(val)
        ? (val as Record<string, string>)
        : {};
    };

    return (
      <div className="space-y-4">
        {schema.sections.map((section) => (
          <Card key={section.key}>
            <CardHeader>
              <CardTitle>{section.title}</CardTitle>
              {section.description && (
                <CardDescription>{section.description}</CardDescription>
              )}
            </CardHeader>
            <CardContent>
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                {section.fields.map((field) => {
                  if (!isVisible(field)) return null;
                  const id = `${formId}-${section.key}-${field.key}`;
                  const err = errors[field.key] || localErrors[field.key] || "";
                  const isWide = WIDE_FIELD_TYPES.has(field.type);

                  return (
                    <div
                      key={field.key}
                      className={cn(
                        "space-y-1.5",
                        isWide && "md:col-span-2",
                      )}
                    >
                      <Label htmlFor={id} className="flex items-center gap-1">
                        <span>{field.label}</span>
                        {field.required && (
                          <span className="text-rose-500" aria-hidden="true">
                            *
                          </span>
                        )}
                      </Label>

                      {field.secret && field.type !== "key_value" ? (
                        <SecretInput
                          id={id}
                          value={String(value[field.key] ?? "")}
                          placeholder={field.placeholder}
                          aria-invalid={Boolean(err)}
                          onChange={(nextVal) => setValue(field.key, nextVal)}
                        />
                      ) : field.type === "text" ||
                        field.type === "url" ||
                        field.type === "email" ? (
                        <Input
                          id={id}
                          type={field.type}
                          value={String(value[field.key] ?? "")}
                          placeholder={field.placeholder}
                          required={field.required}
                          minLength={field.validation?.min_length}
                          maxLength={field.validation?.max_length}
                          aria-invalid={Boolean(err)}
                          className={
                            field.type === "url" ? "font-mono text-xs" : undefined
                          }
                          onChange={(e) => setValue(field.key, e.target.value)}
                        />
                      ) : field.type === "number" ? (
                        <Input
                          id={id}
                          type="number"
                          value={
                            value[field.key] === undefined ||
                            value[field.key] === null
                              ? ""
                              : String(value[field.key])
                          }
                          min={field.validation?.min}
                          max={field.validation?.max}
                          aria-invalid={Boolean(err)}
                          className="tabular-nums"
                          onChange={(e) =>
                            setValue(field.key, Number(e.target.value))
                          }
                        />
                      ) : field.type === "switch" ? (
                        <div className="flex h-9 items-center">
                          <Switch
                            id={id}
                            checked={Boolean(value[field.key])}
                            aria-label={field.label}
                            onCheckedChange={(checked) =>
                              setValue(field.key, checked)
                            }
                          />
                        </div>
                      ) : field.type === "select" ? (
                        <NativeSelect
                          id={id}
                          value={String(value[field.key] ?? "")}
                          aria-invalid={Boolean(err)}
                          onChange={(e) => setValue(field.key, e.target.value)}
                        >
                          {(field.options ?? []).map((opt) => (
                            <option
                              key={String(opt.value)}
                              value={String(opt.value)}
                            >
                              {opt.label}
                            </option>
                          ))}
                        </NativeSelect>
                      ) : field.type === "multi_select" ? (
                        <select
                          id={id}
                          multiple
                          value={stringValues(field.key)}
                          aria-invalid={Boolean(err)}
                          className="flex min-h-[100px] w-full rounded-md border border-input bg-card p-2 text-sm text-foreground focus-visible:border-ring focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/15"
                          onChange={(e) =>
                            setValue(
                              field.key,
                              Array.from(e.target.selectedOptions).map(
                                (o) => o.value,
                              ),
                            )
                          }
                        >
                          {(field.options ?? []).map((opt) => (
                            <option
                              key={String(opt.value)}
                              value={String(opt.value)}
                            >
                              {opt.label}
                            </option>
                          ))}
                        </select>
                      ) : field.type === "textarea" ||
                        field.type === "template" ||
                        field.type === "json" ? (
                        <Textarea
                          id={id}
                          value={String(value[field.key] ?? "")}
                          placeholder={field.placeholder}
                          aria-invalid={Boolean(err)}
                          spellCheck={
                            field.type !== "json" && field.type !== "template"
                          }
                          className={
                            field.type === "json" || field.type === "template"
                              ? "min-h-[120px] font-mono text-xs"
                              : undefined
                          }
                          onChange={(e) => setValue(field.key, e.target.value)}
                          onBlur={() => {
                            if (field.type === "json") validate();
                          }}
                        />
                      ) : field.type === "tags" ||
                        field.type === "email_list" ? (
                        <Input
                          id={id}
                          type="text"
                          // 保留正在输入的分隔符，避免规范化数组后逗号立即消失。
                          defaultValue={stringValues(field.key).join(", ")}
                          placeholder={field.placeholder ?? "使用逗号分隔"}
                          aria-invalid={Boolean(err)}
                          onChange={(e) =>
                            setValue(
                              field.key,
                              e.target.value
                                .split(",")
                                .map((s) => s.trim())
                                .filter(Boolean),
                            )
                          }
                        />
                      ) : field.type === "key_value" ? (
                        <KeyValueEditor
                          id={id}
                          value={keyValues(field.key)}
                          onChange={(nextVal) => setValue(field.key, nextVal)}
                        />
                      ) : null}

                      {field.secret && setSecrets[field.key] && (
                        <div className="flex items-center justify-between gap-2 rounded-md border border-border bg-muted/40 px-2.5 py-1.5 text-xs">
                          <span className="text-muted-foreground">
                            {clearSecretKeys.includes(field.key)
                              ? "保存后清除当前密钥"
                              : "已安全保存，留空保持不变"}
                          </span>
                          <label className="inline-flex cursor-pointer items-center gap-1.5 font-medium text-foreground">
                            <Checkbox
                              checked={clearSecretKeys.includes(field.key)}
                              onCheckedChange={(checked) =>
                                onToggleSecretClear?.(
                                  field.key,
                                  checked === true,
                                )
                              }
                            />
                            清除
                          </label>
                        </div>
                      )}

                      {field.help && (
                        <p className="text-xs text-muted-foreground">
                          {field.help}
                        </p>
                      )}
                      {err && (
                        <p
                          role="alert"
                          className="text-xs text-rose-600 dark:text-rose-400"
                        >
                          {err}
                        </p>
                      )}
                    </div>
                  );
                })}
              </div>
            </CardContent>
          </Card>
        ))}
      </div>
    );
  },
);
