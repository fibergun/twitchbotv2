// Connects an overlay page to the bot. Reconnects by itself when the bot restarts.
// updateHandlers maps an update type to the function that handles it.
function connectToBot(updateHandlers) {
  // The bot only sends the update types this page handles.
  const types = encodeURIComponent(Object.keys(updateHandlers).join(","));
  const socket = new WebSocket(`ws://${location.host}/overlay/updates?types=${types}`);

  socket.onmessage = (event) => {
    const update = JSON.parse(event.data);
    const handleUpdate = updateHandlers[update.type];
    if (handleUpdate) handleUpdate(update.data);
  };

  socket.onclose = () => setTimeout(() => connectToBot(updateHandlers), 2000);
}
