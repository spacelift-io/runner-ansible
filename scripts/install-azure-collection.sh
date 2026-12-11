#!/usr/bin/env ash

/build/install-collection.sh "$1" || exit 1

# Old versions of ansible use `cert_file` in HTTP calls which was removed in Python 3.12.
# Ansible galaxy collection installs will fail on these versions, so we dont install the azure collection there.
# https://github.com/ansible/ansible/pull/80751
if [ "$(python -c "print($ANSIBLE_VERSION > 7.7)")" = "True" ]; then
  # ansible-galaxy leaves the copy bundled with ansible in place when it satisfies the requirement.
  requirements="${ANSIBLE_COLLECTIONS_PATH}/ansible_collections/azure/azcollection/requirements.txt"
  if [ ! -f "$requirements" ]; then
    requirements="$(python -c 'import sysconfig; print(sysconfig.get_path("purelib"))')/ansible_collections/azure/azcollection/requirements.txt"
  fi

  # Remove the uamqp dependency as its known to not build correctly. This package is no longer maintained by the
  # Azure team and older ansible versions do not require iot-hub (which depends on uamqp) so we can remove it
  # from the requirements.
  # https://github.com/Azure/azure-uamqp-python/issues/386
  sed -i '/azure-iot-hub==2.6.1;platform_machine=="x86_64"/d' "$requirements"

  # Install the requirements for the azure collection
  # this is a documented required step for the azure collection
  pip install --no-cache-dir -r "$requirements" || exit 1

  # Reset ansible permissions after installing newer collections
  rm -rf /ansible
  mkdir -p /ansible
  chown spacelift:spacelift /ansible

  chown -R spacelift:spacelift "${ANSIBLE_COLLECTIONS_PATH}"
fi
