// The 3D preview for model blobs and model diffs.
//
// app.js imports this module only when the page contains a [data-model]
// element, so a page with no model downloads neither this file nor the three.js
// bundle it imports. The host element is rendered by the server with a download
// link inside, so a reader without JavaScript or without WebGL still has the
// file.
//
// A viewer is a canvas, a pointer, a few buttons and a small orientation cube.
// A drag turns the model the way a turntable turns what stands on it: sideways
// spins it about its own up axis, up and down tips it over the top, and the two
// mix without ever rolling it. The wheel or a pinch zooms, and the buttons
// repeat the zoom, reset the view and toggle a wireframe, so a reader who only
// clicks can still move around. The cube puts a named side of the model toward
// the reader. Two viewers in one diff turn and zoom together unless the reader
// unlinks them. The model is centred and scaled to a unit sphere, so a part
// exported in millimetres and one in metres frame the same way.

import {
  WebGLRenderer, Scene, PerspectiveCamera, HemisphereLight, DirectionalLight,
  Box3, Vector3, Matrix4, Quaternion, Group, Mesh, MeshStandardMaterial,
  SRGBColorSpace,
  OrbitControls, STLLoader, OBJLoader, GLTFLoader, ThreeMFLoader,
} from './three.bundle.js';

const FORMATS = new Set(['stl', 'obj', 'gltf', 'glb', '3mf']);

// VIEW_FACES is the cube's six face names and labels. The order is the DOM
// order; the buttons are laid out in CSS, not in this order.
const VIEW_FACES = [
  ['front', 'Front'],
  ['back', 'Back'],
  ['right', 'Right'],
  ['left', 'Left'],
  ['top', 'Top'],
  ['bottom', 'Bottom'],
];

// extension is the URL's file extension, ignoring a query or fragment the raw
// link may carry.
const extension = (url) => {
  const clean = (url || '').split(/[?#]/)[0];
  const dot = clean.lastIndexOf('.');
  return dot < 0 ? '' : clean.slice(dot + 1).toLowerCase();
};

// formatOf prefers the server's data-format and falls back to the URL, so an
// element a future surface writes without the attribute still draws.
const formatOf = (host) => {
  const named = (host.dataset.format || '').toLowerCase();
  if (FORMATS.has(named)) return named;
  const ext = extension(host.dataset.model);
  return FORMATS.has(ext) ? ext : '';
};

const loaderFor = (format) => {
  switch (format) {
    case 'stl': return new STLLoader();
    case 'obj': return new OBJLoader();
    case 'gltf':
    case 'glb': return new GLTFLoader();
    case '3mf': return new ThreeMFLoader();
    default: return null;
  }
};

// button makes one control. label is what a reader sees, and title is the same
// action in words: it is the tooltip, the accessible name for a symbol, and what
// a screen reader announces.
const button = (label, title, onClick) => {
  const element = document.createElement('button');
  element.type = 'button';
  element.className = 'model-tool';
  element.textContent = label;
  element.title = title;
  element.setAttribute('aria-label', title);
  element.addEventListener('click', onClick);
  return element;
};

// pressed shows a button that holds a mode. The attribute carries the same state
// to a screen reader, so the drawn and announced states cannot drift apart.
const pressed = (element, on) => {
  element.classList.toggle('active', on);
  element.setAttribute('aria-pressed', on ? 'true' : 'false');
};

// reduceMotion reports the reader's preference, so a snap can arrive at its view
// at once instead of turning there.
const reduceMotion = () => typeof matchMedia === 'function'
  && matchMedia('(prefers-reduced-motion: reduce)').matches;

// The two sides of a diff are one file before and after, drawn in one
// .media-diff. Each is framed the same way, so an orientation means the same
// thing in both, and a reader comparing them wants them turned and zoomed
// together. Viewers that share a container publish their view to the rest
// unless the reader unlinks them to look at each side on its own.
const pairs = new WeakMap();

// pairFor is the shared turn for a host's container, or null when the container
// holds one model and there is nothing to turn with.
const pairFor = (host) => {
  const container = host.closest('.media-diff');
  if (!container || container.querySelectorAll('[data-model]').length < 2) return null;
  let pair = pairs.get(container);
  if (!pair) {
    pair = { linked: true, turn: null, distance: 0, viewers: new Set() };
    pairs.set(container, pair);
  }
  return pair;
};

// disposeTree frees the geometry, materials and textures a loaded model owns.
// A viewer that is swapped out of the page must give its GPU memory back.
const disposeTree = (node) => {
  node.traverse((child) => {
    if (child.geometry && child.geometry.dispose) child.geometry.dispose();
    const materials = child.material == null ? []
      : (Array.isArray(child.material) ? child.material : [child.material]);
    for (const material of materials) {
      if (!material) continue;
      for (const value of Object.values(material)) {
        if (value && value.isTexture && value.dispose) value.dispose();
      }
      if (material.dispose) material.dispose();
    }
  });
};

export const upgrade = (host) => {
  if (!host || host.dataset.modelReady) return;
  // An HTMX swap can replace a pane before the module has finished loading.
  if (!host.isConnected) return;
  host.dataset.modelReady = 'loading';

  const url = host.dataset.model || '';
  const format = formatOf(host);
  const fallback = host.querySelector('.model-fallback');

  const status = document.createElement('p');
  status.className = 'model-status muted';
  status.textContent = 'Loading model…';
  host.append(status);

  const fail = (message) => {
    host.dataset.modelReady = 'failed';
    status.textContent = message;
  };

  const loader = format ? loaderFor(format) : null;
  if (!url || !loader) {
    fail('This file cannot be previewed here.');
    return;
  }

  const canvas = document.createElement('canvas');
  canvas.className = 'model-canvas';
  canvas.setAttribute('role', 'img');
  canvas.setAttribute('aria-label', '3D preview of ' + (host.dataset.title || 'this model'));
  host.prepend(canvas);

  let renderer;
  try {
    renderer = new WebGLRenderer({ canvas, antialias: true, alpha: true });
  } catch (_) {
    canvas.remove();
    fail('This browser cannot draw a 3D preview.');
    return;
  }
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.outputColorSpace = SRGBColorSpace;

  const scene = new Scene();
  // The placed model lives under this group, and a drag turns the group. The
  // camera keeps its line to the model, so the turn has no pole to stop at.
  const spin = new Group();
  scene.add(spin);
  const camera = new PerspectiveCamera(38, 1, 0.01, 100);
  const controls = new OrbitControls(camera, canvas);
  controls.enableDamping = false;
  controls.screenSpacePanning = true;
  // An orbit clamps its polar angle to [0, π], so a vertical drag stops after
  // half a turn. The pointer handler below turns the model itself instead, which
  // has no such stop; OrbitControls is kept for the zoom, the pan and the
  // distance limits the buttons share.
  controls.enableRotate = false;
  controls.minDistance = 0.8;
  controls.maxDistance = 30;

  // A sky/ground hemisphere plus two directional lights: an untextured mesh
  // still shows its form, and the pair is cheap enough for several viewers on
  // one diff page.
  scene.add(new HemisphereLight(0xffffff, 0x30343c, 2.2));
  const key = new DirectionalLight(0xffffff, 2.1);
  key.position.set(2.5, 3, 2);
  scene.add(key);
  const fill = new DirectionalLight(0xffffff, 0.7);
  fill.position.set(-2.5, -1.5, -2);
  scene.add(fill);

  let width = 0;
  let height = 0;
  let root = null;
  let disposed = false;
  // Assigned once the cube exists; render is also called during the initial
  // resize, before a model has loaded.
  let drawCube = () => {};

  const render = () => {
    if (!disposed) {
      renderer.render(scene, camera);
      drawCube();
    }
  };

  // OrbitControls moves the camera and fires change; it does not draw. This
  // viewer renders on demand, so without this the wheel would zoom a picture
  // that never changes. A change is also the moment a zoom belongs to a linked
  // sibling, so the handler below publishes it. adopting and placing mark a
  // camera move this viewer did not ask for, which must not travel back out.
  let adopting = false;
  let placing = false;
  let publishTurn = () => {};
  let publishZoom = () => {};
  const onViewChange = () => {
    render();
    if (!adopting && !placing) publishZoom();
  };
  controls.addEventListener('change', onViewChange);

  // The turn a diff pair shares. adopt takes a sibling's turn and cancels any
  // snap in flight, so two animations cannot fight over the same quaternion.
  let snap = 0;
  const adoptTurn = (turn) => {
    if (snap) { cancelAnimationFrame(snap); snap = 0; }
    spin.quaternion.copy(turn);
    // The sibling's turn is not this viewer's named view any more.
    markView('');
    render();
  };
  // adoptZoom copies a sibling's camera distance but keeps this viewer's own
  // line to its target, so two panes framed at different sizes still share the
  // zoom rather than jumping to a position that only fits one of them. The
  // controls report the copy as a change; adopting suppresses the publish that
  // would send it straight back.
  const adoptZoom = (distance) => {
    if (!(distance > 0)) return;
    const offset = camera.position.clone().sub(controls.target);
    if (offset.lengthSq() === 0) offset.set(1.1, 0.75, 1.4);
    adopting = true;
    camera.position.copy(controls.target).add(offset.setLength(distance));
    controls.update();
    adopting = false;
  };
  const pair = pairFor(host);
  const member = { adopt: adoptTurn, zoom: adoptZoom };
  if (pair) pair.viewers.add(member);

  // publish hands this viewer's turn and zoom to its siblings. A pair starts
  // linked; the Sync button turns the link off. The two halves stay separate so
  // a drag or a view snap publishes only the turn, and the controls publish
  // only the zoom.
  publishTurn = () => {
    if (!pair || !pair.linked) return;
    pair.turn = spin.quaternion.clone();
    for (const other of pair.viewers) {
      if (other !== member) other.adopt(pair.turn);
    }
  };
  publishZoom = () => {
    if (!pair || !pair.linked) return;
    pair.distance = camera.position.distanceTo(controls.target);
    for (const other of pair.viewers) {
      if (other !== member) other.zoom(pair.distance);
    }
  };
  const publish = () => {
    publishTurn();
    publishZoom();
  };

  // viewButtons lets the cube and its accessible list show which view the
  // model is at. A drag off a view clears both, so neither claims an angle the
  // model has left.
  const viewButtons = new Map();
  const markView = (name) => {
    for (const [view, controls] of viewButtons) {
      pressed(controls.accessible, view === name);
      controls.face.classList.toggle('active', view === name);
    }
  };

  // A drag turns the model, not the camera, the way a turntable turns what is
  // standing on it: a horizontal drag spins the model about its own up (Y) axis,
  // so the side facing the reader follows the pointer left and right, and a
  // vertical drag tips it about the screen's horizontal axis. Spin about the
  // model's own up rather than the scene's vertical is what keeps a drag free of
  // roll: that axis cannot move itself, so the model's up stays in the plane the
  // reader sees as vertical however the two axes are mixed inside one diagonal
  // drag, and a tip can carry the model over the top and out upside down with no
  // pole to stop at. This is the arrangement Blender calls a turntable. Spinning
  // about the scene's vertical after a tip does roll, because then the tipped up
  // axis sweeps sideways. A drag across the width, or up the height, of the
  // canvas is one full turn.
  const pointers = new Set();
  let turning = null;
  let turnX = 0;
  let turnY = 0;
  const screenRight = new Vector3();
  const upAxis = new Vector3(0, 1, 0);
  const spinAxis = new Vector3();
  // extractBasis wants three vectors; only the right one is read.
  const scratchUp = new Vector3();
  const scratchOut = new Vector3();

  const endTurn = (event) => {
    pointers.delete(event.pointerId);
    if (canvas.hasPointerCapture(event.pointerId)) canvas.releasePointerCapture(event.pointerId);
    if (turning === event.pointerId) turning = null;
  };

  canvas.addEventListener('pointerdown', (event) => {
    pointers.add(event.pointerId);
    canvas.setPointerCapture(event.pointerId);
    // A second pointer is a pinch, which belongs to OrbitControls' zoom: it
    // cancels the turn instead of turning while the fingers spread.
    if (!root || event.button !== 0 || pointers.size !== 1) {
      turning = null;
      return;
    }
    turning = event.pointerId;
    turnX = event.clientX;
    turnY = event.clientY;
    markView('');
  });

  canvas.addEventListener('pointermove', (event) => {
    if (turning !== event.pointerId) return;
    const dx = event.clientX - turnX;
    const dy = event.clientY - turnY;
    turnX = event.clientX;
    turnY = event.clientY;
    if (dx === 0 && dy === 0) return;
    camera.updateMatrixWorld();
    camera.matrixWorld.extractBasis(screenRight, scratchUp, scratchOut);
    // spinAxis is the model's own up axis in world space. It always lies in the
    // camera's vertical plane and the camera's right is perpendicular to that
    // plane, so the two axes below are always square to each other and neither
    // drag can turn into the other.
    spinAxis.copy(upAxis).applyQuaternion(spin.quaternion);
    spin.rotateOnWorldAxis(spinAxis, dx * (2 * Math.PI) / Math.max(1, canvas.clientWidth));
    spin.rotateOnWorldAxis(screenRight, dy * (2 * Math.PI) / Math.max(1, canvas.clientHeight));
    render();
    publishTurn();
  });

  canvas.addEventListener('pointerup', endTurn);
  canvas.addEventListener('pointercancel', endTurn);

  // A view puts a named side of the model toward the reader. The camera stays
  // where it is and the model turns to meet it, so a view is the turn that maps
  // the model's own axes onto the screen's: front sets +z at the reader with +y
  // up, top puts +y there with +x to the right, right puts +x there with +y up.
  // The targets are built from the camera's basis when asked for, so they hold
  // whatever the zoom.
  const viewTurn = (name) => {
    camera.updateMatrixWorld();
    const right = new Vector3();
    const up = new Vector3();
    const out = new Vector3();
    camera.matrixWorld.extractBasis(right, up, out);
    const neg = (v) => v.clone().negate();
    let x = right;
    let y = up;
    let z = out;
    switch (name) {
      case 'back': x = neg(right); z = neg(out); break;
      case 'right': x = out; z = neg(right); break;
      case 'left': x = neg(out); z = right; break;
      case 'top': y = out; z = neg(up); break;
      case 'bottom': y = neg(out); z = up; break;
      default: break;
    }
    return new Quaternion().setFromRotationMatrix(
      new Matrix4().makeBasis(x, y, z));
  };

  // turnTo eases to a view and publishes each frame the way a drag does, so a
  // linked pair arrives together.
  const turnTo = (target) => {
    if (snap) cancelAnimationFrame(snap);
    snap = 0;
    const from = spin.quaternion.clone();
    if (reduceMotion() || from.angleTo(target) < 0.001) {
      spin.quaternion.copy(target);
      render();
      publishTurn();
      return;
    }
    const start = performance.now();
    const step = (now) => {
      const progress = Math.min(1, (now - start) / 220);
      // A smoothstep leaves and arrives at rest, so the view settles instead of
      // stopping dead at it.
      spin.quaternion.copy(from).slerp(target, progress * progress * (3 - 2 * progress));
      render();
      publishTurn();
      snap = progress < 1 ? requestAnimationFrame(step) : 0;
    };
    snap = requestAnimationFrame(step);
  };

  // fitDistance is the camera distance that puts a unit sphere inside the
  // narrower of the two field-of-view angles, so a narrow pane does not crop
  // the model.
  const fitDistance = () => {
    const vertical = (camera.fov * Math.PI) / 180;
    const horizontal = 2 * Math.atan(Math.tan(vertical / 2) * Math.max(camera.aspect, 0.0001));
    return 1.15 / Math.sin(Math.min(vertical, horizontal) / 2);
  };

  const fit = () => {
    const direction = camera.position.clone().sub(controls.target);
    if (direction.lengthSq() === 0) direction.set(1.1, 0.75, 1.4);
    direction.normalize().multiplyScalar(fitDistance());
    camera.position.copy(controls.target).add(direction);
    camera.lookAt(controls.target);
    camera.updateProjectionMatrix();
    // Framing is this viewer's own doing, not a zoom the reader asked to share.
    // Keep it off the pair while it moves the camera; a reset publishes the
    // result once place has finished.
    placing = true;
    try {
      controls.update();
    } finally {
      placing = false;
    }
    render();
  };

  const resize = () => {
    if (disposed) return;
    const rect = host.getBoundingClientRect();
    const w = Math.max(1, Math.round(rect.width));
    const h = Math.max(1, Math.round(rect.height));
    if (w === width && h === height) return;
    width = w;
    height = h;
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    renderer.setSize(w, h, false);
    if (root) fit();
    else render();
  };

  // place centres the loaded model at the origin, scales its bounding sphere to
  // a unit radius, and frames it. The controls' target is the origin, so zoom
  // stays around what is actually drawn, and the turn is about the model's own
  // centre rather than a corner.
  const place = () => {
    if (!root) return;
    // A snap still in flight would overwrite the reset on its next frame.
    if (snap) { cancelAnimationFrame(snap); snap = 0; }
    // Reset the turn and the scale before measuring: the box is measured in world
    // space, and a previous turn would measure the model at an angle. The world
    // matrix is recomputed here because the measurement below reads the parent's
    // stored matrix rather than rebuilding it.
    spin.quaternion.identity();
    spin.updateMatrixWorld();
    root.scale.setScalar(1);
    root.position.set(0, 0, 0);
    const box = new Box3().setFromObject(root);
    if (box.isEmpty()) throw new Error('empty model');
    const size = box.getSize(new Vector3());
    const center = box.getCenter(new Vector3());
    // The half-diagonal is the box's bounding-sphere radius, so the whole box
    // stays inside the frame whatever angle the reader turns it to.
    const radius = size.length() / 2;
    if (!(radius > 0)) throw new Error('empty model');
    const scale = 1 / radius;
    root.scale.setScalar(scale);
    root.position.copy(center).multiplyScalar(-scale);
    controls.target.set(0, 0, 0);
    camera.position.set(1.1, 0.75, 1.4);
    fit();
  };

  const setWireframe = (on) => {
    if (!root) return;
    root.traverse((node) => {
      if (!node.isMesh || !node.material) return;
      const materials = Array.isArray(node.material) ? node.material : [node.material];
      for (const material of materials) {
        if (material) material.wireframe = on;
      }
    });
    render();
  };

  // zoomBy moves the camera along its line to the orbit target. The buttons and
  // the wheel have to stop in the same place, so the distance is clamped to the
  // limits OrbitControls enforces rather than left to grow without bound. update()
  // fires change, and the change listener above draws the result.
  const zoomBy = (factor) => {
    const offset = camera.position.clone().sub(controls.target);
    const distance = Math.min(
      Math.max(offset.length() * factor, controls.minDistance),
      controls.maxDistance,
    );
    camera.position.copy(controls.target).add(offset.setLength(distance));
    controls.update();
  };

  const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(resize) : null;
  if (observer) observer.observe(host);
  else window.addEventListener('resize', resize);
  resize();

  const dispose = () => {
    if (disposed) return;
    disposed = true;
    if (snap) cancelAnimationFrame(snap);
    if (pair) pair.viewers.delete(member);
    if (observer) observer.disconnect();
    else window.removeEventListener('resize', resize);
    host.removeEventListener('vole:dispose', dispose);
    controls.removeEventListener('change', onViewChange);
    controls.dispose();
    if (root) disposeTree(root);
    renderer.dispose();
    if (renderer.forceContextLoss) renderer.forceContextLoss();
  };
  host.addEventListener('vole:dispose', dispose);

  loader.load(url, (loaded) => {
    if (disposed) return;
    let object = loaded;
    if (format === 'stl') {
      if (!loaded.attributes.normal) loaded.computeVertexNormals();
      object = new Mesh(loaded, new MeshStandardMaterial({
        color: 0x9aa6b2, metalness: 0.05, roughness: 0.6,
      }));
    } else if (format === 'gltf' || format === 'glb') {
      object = loaded.scene || (loaded.scenes && loaded.scenes[0]) || loaded;
    }
    root = new Group();
    root.add(object);
    spin.add(root);
    try {
      place();
    } catch (_) {
      fail('This model is empty.');
      return;
    }
    // The other side may already have been turned or zoomed while this one
    // loaded.
    if (pair && pair.linked) {
      if (pair.turn) adoptTurn(pair.turn);
      if (pair.distance) adoptZoom(pair.distance);
    }
    status.remove();
    if (fallback) fallback.remove();

    const tools = document.createElement('div');
    tools.className = 'model-tools';
    // The pointer turns the model and the wheel or a pinch zooms, and these two
    // repeat the zoom for a reader who only clicks.
    const zoomOut = button('\u2212', 'Zoom out', () => zoomBy(1.25));
    const zoomIn = button('+', 'Zoom in', () => zoomBy(0.8));
    const reset = button('Reset view', 'Reset view', () => {
      markView('');
      place();
      publish();
    });
    const wireframe = button('Wireframe', 'Toggle wireframe', () => {
      const on = !wireframe.classList.contains('active');
      pressed(wireframe, on);
      setWireframe(on);
    });
    tools.append(zoomOut, zoomIn, reset, wireframe);
    // A diff holds two viewers of the same file, and a reader comparing them
    // wants one angle and one zoom in both. The button turns that link off;
    // linking again makes this viewer's view the shared one, so neither jumps
    // on the next drag.
    if (pair) {
      const sync = button('Sync', 'Turn and zoom both models together', () => {
        pair.linked = !pair.linked;
        pressed(sync, pair.linked);
        publish();
      });
      pressed(sync, pair.linked);
      tools.append(sync);
    }

    // The orientation cube is the pointer control; its faces are decorative
    // buttons for the mouse, while the visually hidden list below it is the
    // keyboard and screen-reader control for all six views.
    const cube = document.createElement('div');
    cube.className = 'model-cube';
    cube.setAttribute('aria-hidden', 'true');
    const stage = document.createElement('div');
    stage.className = 'model-cube-stage';

    const views = document.createElement('div');
    views.className = 'model-views';
    for (const [view, label] of VIEW_FACES) {
      const face = document.createElement('button');
      face.type = 'button';
      face.className = 'model-cube-face ' + view;
      face.textContent = label;
      face.title = label + ' view';
      face.tabIndex = -1;
      face.addEventListener('click', () => {
        markView(view);
        turnTo(viewTurn(view));
      });
      stage.append(face);

      const accessible = button(label, label + ' view', () => {
        markView(view);
        turnTo(viewTurn(view));
      });
      views.append(accessible);
      viewButtons.set(view, { accessible, face });
    }
    cube.append(stage);

    // The cube is the model's axes as the main camera sees them. three.js uses
    // y up; CSS uses y down, so F maps between the two. V is world -> camera,
    // S is the model's turn, and F*V*S*F is the rotation CSS should apply to
    // the cube's local (CSS-axis) geometry.
    const flip = new Matrix4().makeScale(1, -1, 1);
    const view = new Matrix4();
    const model = new Matrix4();
    const rotation = new Matrix4();
    const cubeRight = new Vector3();
    const cubeUp = new Vector3();
    const cubeOut = new Vector3();
    drawCube = () => {
      camera.updateMatrixWorld();
      camera.matrixWorld.extractBasis(cubeRight, cubeUp, cubeOut);
      view.makeBasis(cubeRight, cubeUp, cubeOut).transpose();
      model.makeRotationFromQuaternion(spin.quaternion);
      rotation.multiplyMatrices(flip, view)
        .multiply(model)
        .multiply(flip);
      const e = rotation.elements;
      stage.style.transform = 'matrix3d('
        + e.map((value) => value.toFixed(6)).join(',') + ')';
    };
    drawCube();

    host.append(tools, cube, views);
    resize();
  }, undefined, () => {
    fail('This model could not be loaded. Download it to open it in a 3D application.');
  });
};
