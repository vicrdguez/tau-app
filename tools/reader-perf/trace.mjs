import http from "node:http";

const emit = http.Server.prototype.emit;
let handshakeAt;

http.Server.prototype.emit = function (event, ...args) {
  if (event === "request") {
    const [request, response] = args;
    if (request.url === "/v1/") handshakeAt = performance.now();
    if (handshakeAt) {
      const elapsed = () => (performance.now() - handshakeAt).toFixed(1);
      const arrived = elapsed();
      let requestBody = "";
      request.on("data", (chunk) => { requestBody += chunk; });

      const report = (body) => {
        let query = {};
        try {
          query = JSON.parse(requestBody);
        } catch {
          // Empty or incomplete request; still report the response write.
        }
        console.log(`TRACE request@${arrived}ms`, request.url,
          query.project ?? "", query.minEntryId ?? "", query.maxEntryId ?? "",
          query.order ?? "", query.limit ?? "", query.initialEntryLimit ?? "",
          query.entryView ?? "", response.statusCode, `body@${elapsed()}ms`, body?.length);
      };
      const write = response.write;
      const end = response.end;
      response.write = function (body, ...rest) {
        report(body);
        return write.call(this, body, ...rest);
      };
      response.end = function (body, ...rest) {
        if (body) report(body);
        return end.call(this, body, ...rest);
      };
    }
  }
  return emit.call(this, event, ...args);
};
