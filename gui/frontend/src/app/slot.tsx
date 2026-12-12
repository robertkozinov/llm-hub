// A place in the shell that a screen fills from inside its own tree (through a portal), so the
// screen keeps its state and the shell keeps its layout.
import {
  createContext,
  useContext,
  useState,
  type Dispatch,
  type HTMLAttributes,
  type ReactNode,
  type SetStateAction,
} from "react";
import { createPortal } from "react-dom";

type Target = [HTMLElement | null, Dispatch<SetStateAction<HTMLElement | null>>];

export function createSlot(name: string) {
  const Context = createContext<Target | null>(null);
  Context.displayName = name;

  function useTarget(): Target {
    const target = useContext(Context);
    if (!target) throw new Error(`${name} is used outside of its provider`);
    return target;
  }

  function Provider({ children }: { children: ReactNode }) {
    const target = useState<HTMLElement | null>(null);
    return <Context.Provider value={target}>{children}</Context.Provider>;
  }

  /** The element in the shell that receives the content. */
  function Target({
    as: Tag = "div",
    ...rest
  }: HTMLAttributes<HTMLElement> & { as?: "div" | "h1" }) {
    const [, setTarget] = useTarget();
    return <Tag ref={setTarget} {...rest} />;
  }

  /** Puts its children into the Target while mounted. */
  function Fill({ children }: { children: ReactNode }) {
    const [target] = useTarget();
    return target ? createPortal(children, target) : null;
  }

  return { Provider, Target, Fill };
}
