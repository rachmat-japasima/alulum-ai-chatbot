import { cva, type VariantProps } from "class-variance-authority";
import type * as React from "react";
import { Check, Loader2 } from "lucide-react";
import { cn } from "@/lib/utils";

export const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-md text-sm font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground hover:bg-primary/90",
        secondary:
          "bg-secondary text-secondary-foreground hover:bg-secondary/80",
        outline:
          "border bg-transparent hover:bg-accent hover:text-accent-foreground",
        ghost: "hover:bg-accent hover:text-accent-foreground",
        destructive:
          "bg-destructive text-destructive-foreground hover:bg-destructive/90",
      },
      size: {
        default: "h-9 px-4 py-2",
        sm: "h-8 px-3 text-xs",
        lg: "h-10 px-6",
        icon: "size-9",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

export type ButtonProps = React.ComponentProps<"button"> &
  VariantProps<typeof buttonVariants> & {
    /** Spinner while a request is in flight; disables double-submit. */
    loading?: boolean;
    /** Success tick shown only after the server action succeeded. */
    success?: boolean;
    loadingText?: React.ReactNode;
    successText?: React.ReactNode;
  };

export function Button({
  className,
  variant,
  size,
  type = "button",
  loading = false,
  success = false,
  loadingText,
  successText,
  children,
  disabled,
  ...props
}: ButtonProps) {
  const state = loading ? "pending" : success ? "success" : "idle";
  return (
    <button
      type={type}
      disabled={disabled || loading || success}
      aria-busy={loading || undefined}
      data-action-state={state === "idle" ? undefined : state}
      className={cn(buttonVariants({ variant, size }), className)}
      {...props}
    >
      {loading ? (
        <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden />
      ) : success ? (
        <Check className="action-tick" aria-hidden />
      ) : null}
      {loading && loadingText !== undefined
        ? loadingText
        : success && successText !== undefined
          ? successText
          : children}
      {state !== "idle" ? (
        <span role="status" aria-live="polite" className="sr-only">
          {loading ? "Memproses..." : "Berhasil"}
        </span>
      ) : null}
    </button>
  );
}
