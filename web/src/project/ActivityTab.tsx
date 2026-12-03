import { useEvents } from "../api/queries";
import { ErrorNotice, Loading } from "../components/Notice";
import { formatTime } from "../format";

export function ActivityTab({ projectId }: { projectId: string }) {
  const { data, error, hasNextPage, fetchNextPage, isFetching } = useEvents(projectId);
  if (!data) return <Loading error={error} />;
  const events = data.pages.flat();
  if (events.length === 0) return <p>What happens in the project appears here.</p>;
  return (
    <>
      <ol className="events" reversed>
        {events.map((e) => (
          <li key={e.id}>
            <time dateTime={e.created_at}>{formatTime(e.created_at)}</time>
            <span className="text">
              {e.message}
              {e.actor !== "system" && <span className="quiet"> by {e.actor}</span>}
            </span>
          </li>
        ))}
      </ol>
      {error && <ErrorNotice>{error.message}</ErrorNotice>}
      {hasNextPage && (
        // While newer events are being fetched, this would cancel that.
        <button type="button" className="button" disabled={isFetching} onClick={() => void fetchNextPage({ cancelRefetch: false })}>
          Show older
        </button>
      )}
    </>
  );
}
