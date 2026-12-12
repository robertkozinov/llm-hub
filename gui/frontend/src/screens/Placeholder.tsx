import { ScreenToolbar } from "../app/Toolbar";
import styles from "./Placeholder.module.css";

/** A screen not built yet: its title in the toolbar and a note. */
export function Placeholder({ title }: { title: string }) {
  return (
    <>
      <ScreenToolbar title={title} />
      <div className={styles.placeholder}>Экран в разработке</div>
    </>
  );
}
