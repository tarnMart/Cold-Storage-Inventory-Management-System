export function PageHead({ title, sub, extra }: { title: string; sub?: React.ReactNode; extra?: React.ReactNode }) {
  return (
    <div className="page-head">
      <div><h2>{title}</h2>{sub && <div className="sub">{sub}</div>}</div>
      <div>{extra}</div>
    </div>
  );
}
