new (class PreviewRouting {
  constructor() {
    this.base = __FUSION_BASE__;
    this.port = __FUSION_PORT__;
    this.scheme = window.location.protocol;
    this.localHosts = new Set(["localhost", "127.0.0.1", "[::1]"]);
    this.urls = new Set(["src", "href", "action", "formaction", "poster", "background", "data", "xlink:href"]);
    this.address = this.address.bind(this);
    this.css = this.css.bind(this);
    this.attributeValue = this.attributeValue.bind(this);
    this.adaptTree = this.adaptTree.bind(this);
    this.installFetch();
    this.installStreams();
    this.installHistory();
    this.installAttributes();
    this.installDOMInsertion();
    this.installDynamicCSS();
  }

  projectURL() {
    const current = new URL(document.baseURI);
    if (current.pathname.startsWith(this.base)) current.pathname = "/" + current.pathname.slice(this.base.length);
    return current;
  }

  // 当前文档单独持有路由身份；两个标签页不会共享“活动端口”状态。
  address(value, socket = false) {
    const raw = String(value);
    if (!raw || raw.startsWith("#")) return raw;
    let url;
    try { url = new URL(raw, this.projectURL()); } catch { return raw; }
    if (!["http:", "https:", "ws:", "wss:"].includes(url.protocol)) return raw;
    const local = this.port && this.localHosts.has(url.hostname) && url.port === String(this.port);
    if (url.host !== location.host && !local) return raw;
    if (!url.pathname.startsWith(this.base)) url.pathname = this.base + url.pathname.replace(/^\//, "");
    url.host = location.host;
    url.protocol = socket ? (this.scheme === "https:" ? "wss:" : "ws:") : this.scheme;
    return url.href;
  }

  requestInput(input, NativeRequest) {
    return input instanceof NativeRequest || Object.prototype.toString.call(input) === "[object Request]";
  }

  installFetch() {
    const address = this.address;
    const NativeRequest = window.Request;
    const requestInput = input => this.requestInput(input, NativeRequest);
    window.Request = new Proxy(NativeRequest, {
      construct(target, args, constructor) {
        if (!requestInput(args[0])) args[0] = address(args[0]);
        return Reflect.construct(target, args, constructor);
      },
    });
    const nativeFetch = window.fetch;
    window.fetch = async function(input, init) {
      if (requestInput(input)) {
        const mapped = address(input.url);
        if (mapped === input.url) return nativeFetch.call(this, input, init);
        // 跨文档创建的 Request 可能尚未带预览路径；把正文作为字节传递，避免 HTTP/1.1
        // 将 Request.body 重新解释成仅 HTTP/2 支持的流式上传，导致 ALPN 握手失败。
        const request = new NativeRequest(input, init);
        const body = request.body ? await request.arrayBuffer() : undefined;
        return nativeFetch.call(this, mapped, {
          method: request.method, headers: request.headers, body,
          mode: request.mode, credentials: request.credentials, cache: request.cache,
          redirect: request.redirect, referrer: request.referrer, referrerPolicy: request.referrerPolicy,
          integrity: request.integrity, keepalive: request.keepalive, signal: request.signal,
        });
      }
      return nativeFetch.call(this, address(input), init);
    };
  }

  installStreams() {
    const address = this.address;
    const open = XMLHttpRequest.prototype.open;
    XMLHttpRequest.prototype.open = function(method, url, ...rest) {
      return open.call(this, method, address(url), ...rest);
    };
    for (const name of ["WebSocket", "EventSource"]) {
      const Native = window[name];
      if (!Native) continue;
      window[name] = new Proxy(Native, {
        construct(target, args, constructor) {
          args[0] = address(args[0], name === "WebSocket");
          return Reflect.construct(target, args, constructor);
        },
      });
    }
    if (navigator.sendBeacon) {
      const sendBeacon = navigator.sendBeacon.bind(navigator);
      navigator.sendBeacon = (url, data) => sendBeacon(address(url), data);
    }
  }

  installHistory() {
    const address = this.address;
    for (const name of ["pushState", "replaceState"]) {
      const original = history[name];
      history[name] = function(state, unused, url) {
        return original.call(this, state, unused, url == null ? url : address(url));
      };
    }
  }

  css(source) {
    return String(source).replace(/\/\*[\s\S]*?\*\/|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|url\(\s*(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^)]*)\s*\)|@import\s+(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')/gi, token => {
      if (!/^url\(/i.test(token) && !/^@import\s/i.test(token)) return token;
      const isURL = /^url\(/i.test(token);
      const start = isURL ? token.indexOf("(") + 1 : token.search(/["']/);
      const end = isURL ? token.lastIndexOf(")") : token.length;
      const raw = token.slice(start, end).trim();
      const quoted = raw[0] === '"' || raw[0] === "'";
      const value = quoted ? raw.slice(1, -1) : raw;
      const quote = quoted ? raw[0] : '"';
      return token.slice(0, start) + quote + this.address(value) + quote + token.slice(end);
    });
  }

  srcset(value) {
    return String(value).includes("data:") ? value : String(value).split(",").map(part => {
      const [url, ...descriptor] = part.trim().split(/\s+/);
      return [this.address(url), ...descriptor].join(" ");
    }).join(", ");
  }

  attributeValue(name, value) {
    name = name.toLowerCase();
    if (this.urls.has(name)) return this.address(value);
    if (name === "srcset" || name === "imagesrcset") return this.srcset(value);
    if (name === "style") return this.css(value);
    return value;
  }

  installAttributes() {
    const attributeValue = this.attributeValue;
    const setAttribute = Element.prototype.setAttribute;
    this.nativeSetAttribute = setAttribute;
    Element.prototype.setAttribute = function(name, value) {
      return setAttribute.call(this, name, attributeValue(name, value));
    };
    const properties = [
      [HTMLImageElement, ["src", "srcset"]], [HTMLScriptElement, ["src"]],
      [HTMLLinkElement, ["href", "imageSrcset"]], [HTMLIFrameElement, ["src"]],
      [HTMLAnchorElement, ["href"]], [HTMLFormElement, ["action"]],
      [HTMLInputElement, ["src", "formAction"]], [HTMLButtonElement, ["formAction"]],
      [HTMLMediaElement, ["src"]], [HTMLVideoElement, ["poster"]],
      [HTMLSourceElement, ["src", "srcset"]], [HTMLObjectElement, ["data"]],
    ];
    for (const [Type, names] of properties) {
      for (const name of names) {
        const descriptor = Object.getOwnPropertyDescriptor(Type.prototype, name);
        if (!descriptor?.set) continue;
        Object.defineProperty(Type.prototype, name, {
          ...descriptor,
          set(value) { descriptor.set.call(this, attributeValue(name, value)); },
        });
      }
    }
  }

  adaptTree(node) {
    if (!(node instanceof Element) && !(node instanceof DocumentFragment)) return node;
    const elements = node instanceof Element ? [node, ...node.querySelectorAll("*")] : node.querySelectorAll("*");
    for (const element of elements) {
      if (element instanceof HTMLStyleElement) element.textContent = this.css(element.textContent);
      for (const attribute of [...element.attributes]) {
        const mapped = this.attributeValue(attribute.name, attribute.value);
        if (mapped !== attribute.value) this.nativeSetAttribute.call(element, attribute.name, mapped);
      }
    }
    return node;
  }

  installDOMInsertion() {
    const adaptTree = this.adaptTree;
    const css = this.css;
    for (const name of ["appendChild", "insertBefore", "replaceChild"]) {
      const original = Node.prototype[name];
      Node.prototype[name] = function(node, ...rest) { return original.call(this, adaptTree(node), ...rest); };
    }
    for (const Type of [Element, DocumentFragment]) {
      for (const name of ["append", "prepend", "replaceChildren"]) {
        const original = Type.prototype[name];
        if (original) Type.prototype[name] = function(...nodes) { return original.apply(this, nodes.map(adaptTree)); };
      }
    }
    const innerHTML = Object.getOwnPropertyDescriptor(Element.prototype, "innerHTML");
    if (innerHTML?.set) Object.defineProperty(Element.prototype, "innerHTML", {
      ...innerHTML,
      set(value) {
        if (this instanceof HTMLStyleElement) return innerHTML.set.call(this, css(value));
        const template = document.createElement("template");
        innerHTML.set.call(template, value);
        adaptTree(template.content);
        innerHTML.set.call(this, innerHTML.get.call(template));
      },
    });
    const textContent = Object.getOwnPropertyDescriptor(Node.prototype, "textContent");
    if (textContent?.set) Object.defineProperty(Node.prototype, "textContent", {
      ...textContent,
      set(value) { textContent.set.call(this, this instanceof HTMLStyleElement ? css(value) : value); },
    });
  }

  installDynamicCSS() {
    const css = this.css;
    const setProperty = CSSStyleDeclaration.prototype.setProperty;
    CSSStyleDeclaration.prototype.setProperty = function(name, value, priority) {
      return setProperty.call(this, name, css(value), priority);
    };
    for (const name of ["cssText", "background", "backgroundImage", "mask", "maskImage", "borderImage", "listStyleImage", "cursor"]) {
      const descriptor = Object.getOwnPropertyDescriptor(CSSStyleDeclaration.prototype, name);
      if (descriptor?.set) Object.defineProperty(CSSStyleDeclaration.prototype, name, {
        ...descriptor, set(value) { descriptor.set.call(this, css(value)); },
      });
    }
    for (const name of ["insertRule", "replace", "replaceSync"]) {
      const original = CSSStyleSheet.prototype[name];
      if (original) CSSStyleSheet.prototype[name] = function(value, ...rest) {
        return original.call(this, css(value), ...rest);
      };
    }
  }
})();
