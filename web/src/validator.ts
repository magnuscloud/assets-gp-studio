import type { ErrorSchema, RJSFSchema, ValidationData, ValidatorType } from "@rjsf/utils";

/**
 * A tiny validator for the form. The server is the single source of truth for
 * validation (the same engine as the CLI), and the page's Content-Security-Policy
 * forbids runtime code generation, so the form must not compile schemas.
 * The form only needs to know which oneOf/anyOf option a value matches.
 */
function matches(schema: any, value: unknown, root: any): boolean {
  if (!schema || typeof schema !== "object") return true;
  if (schema.$ref && typeof schema.$ref === "string" && schema.$ref.startsWith("#/")) {
    const target = schema.$ref.slice(2).split("/").reduce((n: any, k: string) => n?.[k], root);
    return matches(target, value, root);
  }
  if ("const" in schema && schema.const !== value) return false;
  if (Array.isArray(schema.enum) && !schema.enum.includes(value)) return false;
  if (schema.type) {
    const types = Array.isArray(schema.type) ? schema.type : [schema.type];
    const actual = value === null ? "null" : Array.isArray(value) ? "array" : typeof value === "number" && Number.isInteger(value) ? "integer" : typeof value;
    if (value !== undefined && !types.some((t: string) => t === actual || (t === "number" && actual === "integer"))) return false;
  }
  if (schema.properties && value && typeof value === "object") {
    for (const [k, sub] of Object.entries(schema.properties)) {
      if ((value as any)[k] !== undefined && !matches(sub, (value as any)[k], root)) return false;
    }
    for (const r of schema.required ?? []) if ((value as any)[r] === undefined) return false;
  }
  if (Array.isArray(schema.allOf) && !schema.allOf.every((s: any) => matches(s, value, root))) return false;
  if (Array.isArray(schema.anyOf) && !schema.anyOf.some((s: any) => matches(s, value, root))) return false;
  if (Array.isArray(schema.oneOf) && schema.oneOf.filter((s: any) => matches(s, value, root)).length !== 1) return false;
  return true;
}

const validator: ValidatorType = {
  validateFormData(): ValidationData<any> {
    return { errors: [], errorSchema: {} as ErrorSchema };
  },
  isValid(schema: RJSFSchema, formData: any, rootSchema: RJSFSchema): boolean {
    return matches(schema, formData, rootSchema);
  },
  rawValidation() {
    return { errors: [] };
  },
};

export default validator;
