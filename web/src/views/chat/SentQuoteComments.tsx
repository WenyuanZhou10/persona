// A sent message's comments (the "N comments" chip and what it opens at) load with the first message that carries one,
//, not with the first screen (src/startup-preload.ts FIRST_SCREEN_BUDGET).
import { openSpot } from "../../lib/comments";
import type { DraftQuote } from "../../lib/drafts";
import { getSession } from "../../lib/store";
import { fileCommentPanel, goToComment, SentCommentsChip, type SentComment } from "./CommentCard";

/** The chip of a sent message's comment quotes (`quotes`, only the ones with a comment), as QuoteStack counts them. */
export function SentQuoteComments({ quotes, mid, sid }: { quotes: readonly DraftQuote[]; mid?: string; sid?: string }) {
  const comments: SentComment[] = [];
  for (const q of quotes) {
    if (!q.comment) continue;
    const spot = q.comment.spot;
    const cwd = mid && sid ? getSession(mid, sid)?.cwd : undefined;
    // the path the agent read is relative to the session's folder; with the folder known it opens again
    let open = spot && mid && cwd ? () => openSpot({ ...spot, mid, sid, cwd, path: spot.diff || spot.file.startsWith("/") ? spot.path : `${cwd.replace(/\/+$/, "")}/${spot.file}` }) : undefined;
    if ((q.comment.image && mid && sid) || fileCommentPanel(q.comment.file, mid, sid)) open = () => goToComment(q, { mid, sid });
    // an element of a preview: that session's preview, at the page it was on (the port is the page's)
    const el = q.comment.element;
    const port = el ? Number(new URL(el.url, "http://localhost").port) : 0;
    if (el && mid && sid && cwd && port) open = () => goToComment({ ...q, comment: { ...q.comment!, element: { ...el, mid, sid, cwd, port } } });
    comments.push({ quote: q, n: comments.length + 1, open });
  }
  return <SentCommentsChip comments={comments} />;
}
