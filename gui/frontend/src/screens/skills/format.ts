const dayMonth = new Intl.DateTimeFormat("ru", { day: "numeric", month: "long" });

/** «Используется в 1 диалоге», «в 4 диалогах». */
export function usageText(chats: number): string {
  if (chats === 0) return "Не используется в диалогах";
  const one = chats % 10 === 1 && chats % 100 !== 11;
  return `Используется в ${chats} ${one ? "диалоге" : "диалогах"}`;
}

const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

/** «изменено вчера в 21:40», in the local time of the Mac. */
export function changedText(iso: string, now: Date): string {
  const at = new Date(iso);
  const time = `${at.getHours()}:${String(at.getMinutes()).padStart(2, "0")}`;
  const days = Math.round((startOfDay(now) - startOfDay(at)) / 86_400_000);
  let day: string;
  if (days === 0) day = "сегодня";
  else if (days === 1) day = "вчера";
  else {
    day = dayMonth.format(at);
    if (at.getFullYear() !== now.getFullYear()) day += ` ${at.getFullYear()}`;
  }
  return `изменено ${day} в ${time}`;
}
