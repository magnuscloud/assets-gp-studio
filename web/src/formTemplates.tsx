import type { IconButtonProps } from "@rjsf/utils";

/** rjsf's default add/remove buttons use an icon font this page does not load; use text. */
const textButton = (label: string) => (props: IconButtonProps) => (
  <button type="button" className="link" onClick={props.onClick} disabled={props.disabled} title={label}>{label}</button>
);
export const FORM_TEMPLATES = {
  ButtonTemplates: {
    AddButton: textButton("+ Add"), RemoveButton: textButton("Remove"),
    MoveUpButton: textButton("↑ Up"), MoveDownButton: textButton("↓ Down"),
  },
};
