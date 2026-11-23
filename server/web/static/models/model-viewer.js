// The 3D preview for model blobs and model diffs.
//
// app.js imports this module only when the page contains a [data-model]
// element, so a page with no model downloads neither this file nor the three.js
// bundle it imports. The host element is rendered by the server with a download
// link inside, so a reader without JavaScript or without WebGL still has the
// file.
//
// A viewer is a canvas, a pointer and four controls. Drag turns the model over
// in any direction, the wheel or a pinch zooms, and the buttons repeat the zoom,
// reset the view and toggle a wireframe, so a reader who only clicks can still
// move around. The model is centred and scaled to a unit sphere, so a part
// exported in millimetres and one in metres frame the same way.

import {
  WebGLRenderer, Scene, PerspectiveCamera, HemisphereLight, DirectionalLight,
  Box3, Vector3, Group, Mesh, MeshStandardMaterial, SRGBColorSpace,
  OrbitControls, STLLoader, OBJLoader, GLTFLoader, ThreeMFLoader,
} from './three.bundle.js';

const FORMATS = new Set(['stl', 'obj', 'gltf', 'glb', '3mf']);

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

  const render = () => {
    if (!disposed) renderer.render(scene, camera);
  };

  // OrbitControls moves the camera and fires change; it does not draw. This
  // viewer renders on demand, so without this the wheel would zoom a picture
  // that never changes.
  controls.addEventListener('change', render);

  // A drag turns the model, not the camera. Each move is a rotation about the
  // screen's own right and up axes, so the surface follows the pointer and the
  // model can be rolled over and over in any direction. A drag the height of the
  // canvas is one full turn, the rate the orbit used.
  const pointers = new Set();
  let turning = null;
  let turnX = 0;
  let turnY = 0;
  const screenRight = new Vector3();
  const screenUp = new Vector3();
  const screenOut = new Vector3();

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
  });

  canvas.addEventListener('pointermove', (event) => {
    if (turning !== event.pointerId) return;
    const dx = event.clientX - turnX;
    const dy = event.clientY - turnY;
    turnX = event.clientX;
    turnY = event.clientY;
    if (dx === 0 && dy === 0) return;
    camera.updateMatrixWorld();
    camera.matrixWorld.extractBasis(screenRight, screenUp, screenOut);
    const rate = (2 * Math.PI) / Math.max(1, canvas.clientHeight);
    spin.rotateOnWorldAxis(screenUp, dx * rate);
    spin.rotateOnWorldAxis(screenRight, dy * rate);
    render();
  });

  canvas.addEventListener('pointerup', endTurn);
  canvas.addEventListener('pointercancel', endTurn);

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
    controls.update();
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
    if (observer) observer.disconnect();
    else window.removeEventListener('resize', resize);
    host.removeEventListener('vole:dispose', dispose);
    controls.removeEventListener('change', render);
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
    status.remove();
    if (fallback) fallback.remove();

    const tools = document.createElement('div');
    tools.className = 'model-tools';
    // The pointer turns the model and the wheel or a pinch zooms, and these two
    // repeat the zoom for a reader who only clicks.
    const zoomOut = button('\u2212', 'Zoom out', () => zoomBy(1.25));
    const zoomIn = button('+', 'Zoom in', () => zoomBy(0.8));
    const reset = button('Reset view', 'Reset view', place);
    const wireframe = button('Wireframe', 'Toggle wireframe', () => {
      const on = !wireframe.classList.contains('active');
      wireframe.classList.toggle('active', on);
      setWireframe(on);
    });
    tools.append(zoomOut, zoomIn, reset, wireframe);
    host.append(tools);
    resize();
  }, undefined, () => {
    fail('This model could not be loaded. Download it to open it in a 3D application.');
  });
};
