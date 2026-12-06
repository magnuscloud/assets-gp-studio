/** The product name as its wordmark: first word in white, the rest in gold (on the navy bar). */
export default function Wordmark({ name }: { name: string }) {
  const [first, ...rest] = name.split(" ");
  return (
    <span className="wordmark">
      {first}
      {rest.length > 0 && <span className="wordmark-2">{" " + rest.join(" ")}</span>}
    </span>
  );
}
