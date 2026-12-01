// field.tsx 就近测试：全组件渲染 + FieldError 三分支（children / 单错误 / 多错误含 undefined 项）。
import { describe, expect, it } from "vitest";
import { render, screen } from "../../test/render";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSeparator,
  FieldSet,
  FieldTitle,
} from "./field";

describe("field primitives", () => {
  it("renders all structural components with their data-slot attributes", () => {
    render(
      <FieldSet>
        <FieldLegend>legend legend</FieldLegend>
        <FieldLegend variant="label">legend label</FieldLegend>
        <FieldGroup>
          <Field orientation="horizontal">
            <FieldLabel htmlFor="in">label</FieldLabel>
            <FieldContent>
              <input id="in" />
              <FieldTitle>title</FieldTitle>
              <FieldDescription>desc with https://example.com</FieldDescription>
            </FieldContent>
          </Field>
          <FieldSeparator>or</FieldSeparator>
          <FieldSeparator />
        </FieldGroup>
      </FieldSet>,
    );
    expect(screen.getByText("legend legend").dataset.variant).toBe("legend");
    expect(screen.getByText("legend label").dataset.variant).toBe("label");
    expect(screen.getByText("label").closest('[data-slot="field"]')).toHaveAttribute("data-orientation", "horizontal");
    expect(screen.getByText("title")).toBeInTheDocument();
    expect(screen.getByText("desc with https://example.com")).toBeInTheDocument();
    expect(screen.getByText("or")).toBeInTheDocument();
  });

  it("FieldError: children win over errors", () => {
    render(<FieldError errors={[{ message: "from errors" }]}>custom child</FieldError>);
    expect(screen.getByRole("alert")).toHaveTextContent("custom child");
  });

  it("FieldError: single error renders its message, blank message falls to (empty) list", () => {
    const first = render(<FieldError errors={[{ message: "only one" }]} />);
    expect(first.container.querySelector('[role="alert"]')).toHaveTextContent("only one");

    const second = render(<FieldError errors={[{ message: "" }]} />);
    expect(second.container.querySelectorAll('[role="alert"] ul li')).toHaveLength(0);
  });

  it("FieldError: multiple errors render a list, undefined entries skipped", () => {
    const { container } = render(
      <FieldError
        errors={[{ message: "first" }, undefined, { message: "third" }, {}]}
      />,
    );
    const alert = container.querySelector('[role="alert"]')!;
    expect(alert.querySelectorAll("li")).toHaveLength(2);
    expect(alert).toHaveTextContent("first");
    expect(alert).toHaveTextContent("third");
  });

  it("FieldError without errors and without children renders nothing", () => {
    const { container } = render(<FieldError />);
    expect(container.querySelector('[role="alert"]')).toBeNull();
  });
});
