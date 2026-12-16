import styles from "./ProgressRing.module.css";

type Props = {
  /** 0…1, or null while unknown (the ring spins). */
  progress: number | null;
  /** With onStop the ring is a stop button (figure 11). */
  onStop?: () => void;
  label?: string;
  size?: number;
};

const STROKE = 2.5;

/** The download ring of figure 11, with a stop square inside. */
export function ProgressRing({ progress, onStop, label = "Остановить", size = 26 }: Props) {
  const r = (size - STROKE) / 2;
  const circumference = 2 * Math.PI * r;
  const known = progress !== null;
  const value = known ? Math.min(Math.max(progress, 0), 1) : 0.25;
  const ring = (
    <svg
      width={size}
      height={size}
      viewBox={`0 0 ${size} ${size}`}
      className={known ? styles.ring : `${styles.ring} ${styles.spin}`}
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={known ? Math.round(value * 100) : undefined}
    >
      <circle cx={size / 2} cy={size / 2} r={r} className={styles.track} strokeWidth={STROKE} />
      <circle
        cx={size / 2}
        cy={size / 2}
        r={r}
        className={styles.value}
        strokeWidth={STROKE}
        strokeDasharray={circumference}
        strokeDashoffset={circumference * (1 - value)}
        transform={`rotate(-90 ${size / 2} ${size / 2})`}
      />
      {onStop && (
        <rect
          x={size / 2 - 4}
          y={size / 2 - 4}
          width={8}
          height={8}
          rx={1.5}
          className={styles.stop}
        />
      )}
    </svg>
  );
  if (!onStop) return ring;
  return (
    <button type="button" className={styles.button} aria-label={label} onClick={onStop}>
      {ring}
    </button>
  );
}
